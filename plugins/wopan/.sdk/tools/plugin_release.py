"""Plugin release checks against an immutable host; no host source is built."""
import argparse
import ast
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
BASELINE = ROOT / 'plugins/host-baseline.json'
PYTHON_SDK = 'app/pluginpython/flowpan.py'
OFFLINE_RESOURCE_KINDS = ('bt', 'ed2k', 'thunder', 'url', 'offline')
PYTHON_ENTRY_POINTS = {'handle', 'run', 'storage', 'recognition', 'media_scrape'}
PYTHON_HANDLERS = PYTHON_ENTRY_POINTS | {'config_validate', 'health', 'migrate'}
PYTHON_DEV_DIRS = {'app', 'sdk', 'tests', 'tools', 'ui', 'venv', '__pycache__', 'vendor', 'node_modules', 'testdata'}
PYTHON_REQUIREMENT = re.compile(
    r'([A-Za-z0-9](?:[A-Za-z0-9._-]{0,126}[A-Za-z0-9])?)[ \t]*==[ \t]*([0-9][A-Za-z0-9._+!-]{0,127})')


def read_json(path):
    return json.loads(Path(path).read_text(encoding='utf-8-sig'))


def write_json(path, data):
    Path(path).write_text(json.dumps(data, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def sha(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def run(argv, **kwargs):
    result = subprocess.run([str(v) for v in argv], check=True, **kwargs)
    return result


def sdk_files(root=ROOT):
    return {p.relative_to(root).as_posix(): sha(p)
            for folder in ('app/pluginapi', 'sdk/pluginwasm')
            for p in sorted((root / folder).glob('*.go')) if not p.name.endswith('_test.go')}


def sdk_digest(sources):
    return hashlib.sha256(json.dumps(sources, sort_keys=True, separators=(',', ':')).encode()).hexdigest()


def baseline(path=BASELINE):
    data = read_json(path)
    if data.get('schema_version') != 1 or not re.fullmatch(r'sha256:[0-9a-f]{64}', data.get('image_id', '')):
        raise ValueError('baseline must pin an immutable Docker image ID')
    if data.get('id') != data['capabilities']['contract']['host_version']:
        raise ValueError('baseline version differs from captured host contract')
    return data


def baseline_sdk(base, runtime):
    if runtime == 'python':
        if not base.get('python_sdk_sha256') or not base['capabilities']['contract']['features'].get('runtime.python'):
            raise ValueError('baseline lacks the Python SDK or runtime.python')
        return base['python_sdk_sha256']
    return base['sdk_sha256']


def sdk_lock(root=ROOT, target=None, base=None, runtime='wasm'):
    base = base or baseline()
    expected = baseline_sdk(base, runtime)
    if runtime == 'python':
        digest = sha(root / PYTHON_SDK)
        sources = {PYTHON_SDK: digest}
    else:
        sources = sdk_files(root)
        digest = sdk_digest(sources)
    if digest != expected:
        raise ValueError('SDK differs from the pinned release baseline; validate and version a new SDK baseline')
    data = dict(schema_version=1, baseline=base['id'], image_id=base['image_id'],
                sdk_sha256=digest, files=sources)
    if target:
        write_json(target, data)
    return data


def check_sdk_lock(root=ROOT, base=None, runtime='wasm'):
    base = base or baseline()
    lock = root / 'SDK.lock.json'
    current = sdk_lock(root, base=base, runtime=runtime)
    if lock.is_file() and read_json(lock) != current:
        raise ValueError('SDK.lock.json does not match the exported SDK or baseline')
    return current


def python_module(name):
    return re.fullmatch(r'[A-Za-z_][A-Za-z0-9_]*', name)


def python_files(directory, root=None):
    """Use the same set of runtime sources for static analysis and staging."""
    root = root or directory
    for path in sorted(directory.iterdir()):
        if path.is_symlink():
            raise ValueError('Python package sources must not be symbolic links')
        if path.is_dir():
            if path.name not in PYTHON_DEV_DIRS and python_module(path.name):
                yield from python_files(path, root)
            continue
        relative = path.relative_to(root).as_posix()
        if relative in {'build.py', 'setup.py', 'flowpan.py'}:
            continue
        if relative != 'requirements.txt' and (path.suffix != '.py' or not python_module(path.stem)):
            continue
        if not path.is_file() or path.stat().st_size > 4 << 20:
            raise ValueError(f'{relative}: expected a regular file of at most 4 MiB')
        yield path


def validate_requirements(path):
    if path.stat().st_size > 64 * 1024:
        raise ValueError('requirements.txt exceeds 64 KiB')
    packages = set()
    for line, text in enumerate(path.read_bytes().decode('utf-8-sig').split('\n'), 1):
        requirement = text.partition('#')[0].strip()
        if not requirement:
            continue
        match = PYTHON_REQUIREMENT.fullmatch(requirement)
        if not match:
            raise ValueError(f'requirements.txt:{line}: expected name==version')
        name = re.sub(r'[._-]+', '-', match.group(1).lower())
        if name in packages:
            raise ValueError(f'requirements.txt:{line}: duplicate package {name}')
        packages.add(name)
        if len(packages) > 64:
            raise ValueError('requirements.txt exceeds 64 packages')


def valid_python_handler(node):
    args = node.args
    positional = len(args.posonlyargs) + len(args.args)
    return (isinstance(node, ast.FunctionDef) and positional - len(args.defaults) <= 2
            and (positional >= 2 or args.vararg is not None)
            and None not in args.kw_defaults)


def python_sdk_methods(root):
    """Read tool names directly from the pinned Host wrappers, without importing the SDK."""
    sdk = ast.parse((root / PYTHON_SDK).read_text(encoding='utf-8-sig'))
    host = next(node for node in sdk.body if isinstance(node, ast.ClassDef) and node.name == 'Host')
    methods = {}
    for method in host.body:
        if not isinstance(method, ast.FunctionDef):
            continue
        for node in ast.walk(method):
            if (isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute) and node.func.attr == 'call'
                    and node.args and isinstance(node.args[0], ast.Constant) and isinstance(node.args[0].value, str)):
                methods.setdefault(method.name, set()).add(node.args[0].value)
    return methods


def python_report(directory, capabilities, root=ROOT):
    if not (directory / 'main.py').is_file():
        raise ValueError('Python package requires main.py')
    known = {tool['name'] for tool in capabilities['tools']}
    methods = python_sdk_methods(root)
    calls, dynamic = set(), set()
    for index, path in enumerate(python_files(directory), 1):
        if index >= capabilities['contract']['limits']['package_files']:
            raise ValueError('Python sources and manifest exceed the host package file limit')
        relative = path.relative_to(directory).as_posix()
        if relative == 'requirements.txt':
            validate_requirements(path)
            continue
        try:
            tree = ast.parse(path.read_text(encoding='utf-8-sig'), filename=relative)
            compile(tree, relative, 'exec')
        except SyntaxError as exc:
            raise ValueError(f'{relative}:{exc.lineno}: {exc.msg}') from exc
        host_names = {'host'}
        if relative == 'main.py':
            handlers = {node.name: node for node in tree.body
                        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)) and node.name in PYTHON_HANDLERS}
            if PYTHON_ENTRY_POINTS.isdisjoint(handlers) or not all(map(valid_python_handler, handlers.values())):
                raise ValueError('main.py needs synchronous Flowpan handlers accepting (request, host)')
            for handler in handlers.values():
                args = handler.args.posonlyargs + handler.args.args
                if len(args) >= 2:
                    host_names.add(args[1].arg)
        for node in ast.walk(tree):
            if not isinstance(node, ast.Call) or not isinstance(node.func, ast.Attribute):
                continue
            receiver = node.func.value
            if not isinstance(receiver, ast.Name) or receiver.id not in host_names:
                continue
            if node.func.attr != 'call':
                calls.update(methods.get(node.func.attr, ()))
                continue
            key = node.args[0] if node.args else next((kw.value for kw in node.keywords if kw.arg == 'method'), None)
            if isinstance(key, ast.Constant) and isinstance(key.value, str):
                calls.add(key.value)
            else:
                dynamic.add(f'{relative}:{node.lineno}')
    return dict(tools=sorted(calls & known), dynamic_calls=sorted(dynamic), unknown_tools=sorted(calls - known))


def source_report(directory, baseline_path=BASELINE, root=ROOT, go=None, runtime='wasm'):
    if runtime == 'python':
        return python_report(directory, baseline(baseline_path)['capabilities'], root)
    source = directory / 'plugin' if (directory / 'plugin/main.go').is_file() else directory
    argv = [go or os.environ.get('FLOWPAN_GO', 'go'), 'run', str(root / 'tools/plugin-scan/main.go'),
            '-plugin', str(source), '-sdk', str(root / 'sdk/pluginwasm'), '-catalog', str(baseline_path)]
    return json.loads(run(argv, cwd=root, stdout=subprocess.PIPE, encoding='utf-8').stdout)


def offline_resource_kinds(resources):
    """Mirror pluginapi.ResourceProvider.validKinds. None denotes an invalid declaration."""
    if resources is None:
        return ()
    if not isinstance(resources, dict):
        return None
    primary, kinds = resources.get('kind'), resources.get('kinds')
    if primary not in (None, ''):
        return (primary,) if primary in OFFLINE_RESOURCE_KINDS and kinds is None else None
    if kinds is None:
        return ()
    if not isinstance(kinds, list) or any(kind not in OFFLINE_RESOURCE_KINDS for kind in kinds):
        return None
    return kinds if len(kinds) == len(set(kinds)) else None


def required_features(manifest):
    definition = manifest.get('definition') or {}
    features = {'manifest.requirements': 1}
    if (manifest.get('runtime') or {}).get('kind') == 'python':
        features['runtime.python'] = 1
    if definition.get('pages'):
        features['ui.pages'] = 1
    if definition.get('provides') or definition.get('uses'):
        features['plugins.capabilities'] = 1
    if definition.get('media_scrape'):
        features['media.scrape-provider'] = 1
    for kind in offline_resource_kinds(definition.get('resources')) or ():
        features['resources.' + kind] = 1
    if (definition.get('interaction') or {}).get('menus'):
        features['interaction.menus'] = 1
    if any(a.get('continuable') for a in definition.get('actions', [])):
        features['jobs.continuation'] = 1
    fields = list(definition.get('fields', []))
    fields += [f for a in definition.get('actions', []) for f in a.get('input_fields', [])]
    storage = definition.get('storage') or {}
    if storage.get('endpoint_field'):
        features['storage.account-endpoint'] = 1
    fields += storage.get('fields', [])
    fields += [f for group in (storage.get('task_fields') or {}).values() for f in group]
    if any(f.get('options_source') for f in fields):
        features['actions.dynamic-options'] = 1
    if any('flowpan.files' in (f.get('extensions') or {}) for f in fields):
        features['ui.file-picker'] = 1
    if 'files.publish' in manifest.get('requires', {}).get('tools', []):
        features['files.verified-publish'] = 1
    return features


def agent_capabilities(manifest):
    definition = manifest.get('definition') or manifest
    extension = (definition.get('extensions') or {}).get('flowpan.agent')
    if not isinstance(extension, dict) and manifest.get('definition'):
        extension = (manifest.get('extensions') or {}).get('flowpan.agent')
    if not isinstance(extension, dict):
        return []
    capabilities = extension.get('capabilities')
    return capabilities if isinstance(capabilities, list) else []


_AGENT_BROWSER_HOST = re.compile(r'(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?')
_SITE_PAGES = ('/', '/index.php', '/torrents.php')
_MANUAL_PAGES = ('/index.html', '/home', '/admin', '/admin/console', '/admin/dashboard',
                 '/console', '/dashboard', '/account', '/profile', '/settings')


def valid_agent_browser_skill(definition, capability):
    browser = capability.get('browser')
    if (not isinstance(browser, dict) or set(browser) != {'origin', 'path', 'steps'}
            or capability.get('entry_tool') != 'browser' or capability.get('requires_enabled') is not True
            or set(capability) - {'id', 'label', 'kind', 'browser', 'entry_tool', 'read_only',
                                  'requires_confirmation', 'requires_enabled'}):
        return False
    origin, path, steps = browser['origin'], browser['path'], browser['steps']
    if not isinstance(origin, str) or not origin.startswith('https://'):
        return False
    host = origin[len('https://'):]
    if len(host) > 253 or not _AGENT_BROWSER_HOST.fullmatch(host):
        return False
    access, permissions = definition.get('browser'), definition.get('permissions')
    if (not isinstance(access, dict) or not isinstance(access.get('hosts'), list)
            or host not in access['hosts'] or not isinstance(permissions, list) or 'browser.use' not in permissions):
        return False
    if steps == ['handoff']:
        if path not in _SITE_PAGES + _MANUAL_PAGES:
            return False
    elif path not in _SITE_PAGES or steps not in (
            ['observe'], ['observe', 'handoff'], ['observe', 'checkin'], ['observe', 'handoff', 'checkin']):
        return False
    checkin = 'checkin' in steps
    return (capability.get('read_only') is (not checkin)
            and capability.get('requires_confirmation', False) is checkin)


def validate_agent_capabilities(manifest):
    definition = manifest.get('definition') or manifest
    actions = {a.get('id'): a for a in definition.get('actions', [])}
    storage = definition.get('storage') or {}
    scrape = {p.get('id') for p in (definition.get('media_scrape') or {}).get('providers', [])}
    allowed_tools = {'plugin_execute', 'plugin_scrape_probe', 'resource_search', 'resource_transfer',
                     'cloud_sources', 'cloud_storage', 'cloud_file_stats', 'cloud_files',
                     'cloud_file_action', 'direct_transfer', 'api_call', 'browser'}
    errors, seen = [], set()
    capabilities = agent_capabilities(manifest)
    if not capabilities:
        return ['definition.extensions.flowpan.agent.capabilities is required']
    storage_features = storage.get('capabilities', [])
    if not isinstance(storage_features, list):
        return ['storage.capabilities must be a list']
    links = storage.get('share_links', [])
    if not isinstance(links, list) or len(links) > 16 or any(
            not isinstance(rule, dict) or not isinstance(rule.get('host'), str) or not rule['host'].strip()
            or not isinstance(rule.get('path_pattern'), str) or not rule['path_pattern'].startswith('^/')
            for rule in links):
        errors.append('invalid storage.share_links rules')
    if ('share' in storage_features) != bool(links):
        errors.append('storage share capability and storage.share_links must be declared together')
    allowed_stages = {'discover', 'inspect', 'prepare', 'execute', 'monitor', 'verify', 'diagnose', 'repair', 'recheck', 'deliver'}
    for capability in capabilities:
        if not isinstance(capability, dict):
            errors.append('invalid Agent capability')
            continue
        capability_id = capability.get('id')
        kind = capability.get('kind')
        if not isinstance(capability_id, str) or not capability_id or capability_id in seen or not capability.get('label'):
            errors.append('invalid Agent capability id: ' + str(capability_id))
            continue
        seen.add(capability_id)
        if kind == 'browser':
            if not valid_agent_browser_skill(manifest.get('definition') or {}, capability):
                errors.append('invalid Agent browser skill: ' + capability_id)
            continue
        if 'browser' in capability or capability.get('entry_tool') == 'browser':
            errors.append('Agent browser requires a browser capability: ' + capability_id)
        if capability.get('entry_tool') not in allowed_tools:
            errors.append('invalid Agent entry tool: ' + capability_id)
        if capability.get('entry_tool') == 'direct_transfer':
            if kind != 'storage' or capability.get('read_only'):
                errors.append('Agent direct_transfer requires a writable storage capability: ' + capability_id)
            if 'offline' not in storage_features and not ('share' in storage_features and links):
                errors.append('Agent direct_transfer requires share with share_links or offline: ' + capability_id)
        stages = capability.get('stages', [])
        if not isinstance(stages, list) or len(stages) != len(set(stages)) or any(stage not in allowed_stages for stage in stages):
            errors.append('invalid Agent stages: ' + capability_id)
        if kind == 'action':
            action = actions.get(capability.get('action_id'))
            if not action or capability.get('entry_tool') != 'plugin_execute':
                errors.append('Agent action does not reference a real action: ' + capability_id)
                continue
            if capability.get('read_only', False) != (action.get('kind') == 'probe'):
                errors.append('Agent action read_only differs from action kind: ' + capability_id)
            if capability.get('requires_confirmation', False) != action.get('danger', False):
                errors.append('Agent action confirmation differs from action danger: ' + capability_id)
            runtime_kind = (manifest.get('runtime') or {}).get('kind')
            if capability.get('requires_enabled', False) != (action.get('requires_enabled', False) or runtime_kind in ('wasm', 'python')):
                errors.append('Agent action enabled requirement differs from action: ' + capability_id)
            if capability.get('continuable', False) != action.get('continuable', False):
                errors.append('Agent action continuation differs from action: ' + capability_id)
            if capability.get('cancellable', False) != action.get('cancellable', False):
                errors.append('Agent action cancellation differs from action: ' + capability_id)
            if capability.get('requires_account_selection') and not capability.get('account_field'):
                errors.append('Agent multi-account action lacks account_field: ' + capability_id)
        elif kind == 'media_scrape':
            if capability.get('provider_id') not in scrape or capability.get('entry_tool') != 'plugin_scrape_probe' or not capability.get('read_only'):
                errors.append('invalid Agent media scrape capability: ' + capability_id)
        elif kind == 'storage':
            if not storage.get('id') or capability.get('provider_id') != storage['id']:
                errors.append('invalid Agent storage capability: ' + capability_id)
        elif kind == 'resource':
            if not definition.get('resources') or capability.get('entry_tool') not in {'resource_search', 'resource_transfer'}:
                errors.append('invalid Agent resource capability: ' + capability_id)
        elif kind != 'provider':
            errors.append('invalid Agent capability kind: ' + capability_id)
    return errors


def validate_manifest(manifest, capabilities, report):
    """Lint known calls; dynamic dispatch is explicitly reported, never certified."""
    runtime = manifest.get('runtime', {})
    if runtime.get('kind') not in ('wasm', 'python'):
        return validate_agent_capabilities(manifest)
    errors = []
    # Every publishable plugin declares the exact entry points the Agent may use.
    errors.extend(validate_agent_capabilities(manifest))
    definition = manifest.get('definition') or {}
    if definition.get('pt_adapter') is not None or 'pt.adapter' in manifest.get('permissions', []):
        errors.append('PT site adapters are unsupported')
    if offline_resource_kinds(definition.get('resources')) is None:
        errors.append('declare resources.kind or a unique resources.kinds list using ' + ', '.join(OFFLINE_RESOURCE_KINDS))
    if runtime['kind'] == 'python' and (runtime.get('module') != 'main.py' or definition.get('runtime') != 'python'):
        errors.append('Python plugins require runtime.module=main.py and definition.runtime=python')
    required = manifest.get('requires') or {}
    optional = manifest.get('optional') or {}
    tools = {t['name']: t for t in capabilities['tools']}
    contract = capabilities['contract']
    declared = set(required.get('tools', [])) | set(optional.get('tools', []))
    permissions = set(manifest.get('permissions', []))
    # The pinned release image predates removal of the native download manager.
    if 'downloads.read' in permissions or 'downloads.list' in declared:
        errors.append('Native downloader access is unsupported')
    if required.get('api_version') != contract['api_version']:
        errors.append('requires.api_version must declare the baseline API version')
    for key in ('id', 'version'):
        if manifest.get(key) != definition.get(key):
            errors.append('definition.' + key + ' differs from manifest')
    if permissions != set(definition.get('permissions', [])):
        errors.append('definition permissions differ from manifest')
    if not re.fullmatch(r'v?\d+(?:\.\d+)*(?:-[\w.-]+)?(?:\+[\w.-]+)?', manifest.get('version', '')):
        errors.append('release version must support numeric comparison')
    if not manifest.get('release', {}).get('notes', '').strip():
        errors.append('release.notes is required')
    for name, version in required_features(manifest).items():
        actual = required.get('features', {}).get(name, 0)
        if not isinstance(actual, int) or isinstance(actual, bool) or actual < version:
            errors.append('missing required feature: ' + name)
    for name in report['unknown_tools']:
        if name not in optional.get('tools', []):
            errors.append('unknown SDK tool: ' + name)
    for name in report['tools']:
        if name not in declared:
            errors.append('undeclared source tool: ' + name)
    for name in sorted(declared):
        spec = tools.get(name)
        if spec is None:
            if name in required.get('tools', []):
                errors.append('baseline lacks required tool: ' + name)
            continue
        if spec['permission'] and spec['permission'] not in permissions:
            errors.append('missing permission for ' + name + ': ' + spec['permission'])
    for name, version in required.get('features', {}).items():
        if not isinstance(version, int) or isinstance(version, bool) or version < 1:
            errors.append('invalid required feature version: ' + name)
        elif contract['features'].get(name, 0) < version:
            errors.append('baseline lacks required feature: ' + name)
    for name, value in required.get('limits', {}).items():
        if contract['limits'].get(name, 0) < value:
            errors.append('baseline limit is insufficient: ' + name)
    return errors


def check_plugin(directory, baseline_path=BASELINE, go=None):
    directory = Path(directory).resolve()
    base = baseline(baseline_path)
    manifest = read_json(directory / 'manifest.json')
    runtime = manifest['runtime']['kind']
    if runtime not in ('wasm', 'python'):
        errors = validate_agent_capabilities(manifest)
        if errors:
            raise ValueError(manifest['id'] + ': ' + '; '.join(errors))
        return manifest, dict(tools=[], dynamic_calls=[], unknown_tools=[])
    report = source_report(directory, baseline_path, go=go, runtime=runtime)
    errors = validate_manifest(manifest, base['capabilities'], report)
    if errors:
        raise ValueError(manifest['id'] + ': ' + '; '.join(errors))
    return manifest, report


def discover_modules(root=ROOT):
    return sorted({p.parent for folder in ('plugins', 'sdk') for p in (root / folder).rglob('go.mod')
                   if not any(part in {'vendor', 'node_modules', 'testdata', 'dist'} for part in p.relative_to(root).parts)})


class Host:
    def __init__(self, base, stage, executable=None, executable_sha256=None):
        self.base, self.stage = base, Path(stage).resolve()
        self.executable = Path(executable).resolve() if executable else None
        if self.executable:
            if not executable_sha256 or sha(self.executable) != executable_sha256:
                raise ValueError('--host requires its exact --host-sha256')
        captured = json.loads(self.call(['plugin', 'capabilities']).stdout)
        if captured != base['capabilities']:
            raise ValueError('host capability snapshot differs from the pinned baseline')

    def call(self, args):
        if self.executable:
            mapped = [str(self.stage / a.removeprefix('/release/')) if a.startswith('/release/') else a for a in args]
            argv = [self.executable, *mapped]
        else:
            argv = ['docker', 'run', '--rm', '--pull=never', '--network', 'none', '--platform', self.base['platform'],
                    '--mount', 'type=bind,source=' + str(self.stage) + ',target=/release',
                    '--entrypoint', 'flowpan', self.base['image_id'], *args]
        return run(argv, stdout=subprocess.PIPE, encoding='utf-8')


def build(args):
    directory, output = Path(args.plugin).resolve(), Path(args.out).resolve()
    if output.exists():
        raise ValueError('release output already exists; use a new release directory')
    base = baseline(args.baseline)
    manifest, report = check_plugin(directory, args.baseline, args.go)
    runtime = manifest['runtime']['kind']
    if runtime not in ('wasm', 'python'):
        raise ValueError('only external WASM and Python plugins are built here')
    lock = check_sdk_lock(base=base, runtime=runtime)
    # The exported build script places the staging directory inside the project.
    sources = list(python_files(directory)) if runtime == 'python' else []
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='plugin-candidate-', dir=output.parent) as tmp:
        stage = Path(tmp)
        shutil.copy2(directory / 'manifest.json', stage / 'manifest.json')
        if (directory / 'ui').is_dir():
            shutil.copytree(directory / 'ui', stage / 'ui')
        if runtime == 'python':
            for path in sources:
                destination = stage / path.relative_to(directory)
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(path, destination)
        else:
            module = Path(manifest['runtime']['module'])
            if module.is_absolute() or '..' in module.parts:
                raise ValueError('module path must stay inside the package')
            (stage / module).parent.mkdir(parents=True, exist_ok=True)
            source = directory / 'plugin' if (directory / 'plugin/main.go').is_file() else directory
            env = dict(os.environ, GOOS='wasip1', GOARCH='wasm', CGO_ENABLED='0')
            run([args.go, 'build', '-trimpath', '-buildvcs=false', '-ldflags=-s -w', '-o', stage / module, '.'], cwd=source, env=env)
        host = Host(base, stage, args.host, args.host_sha256)
        host.call(['plugin', 'pack', '--release', '--dir', '/release', '--out', '/release/candidate.zip'])
        checked = json.loads(host.call(['plugin', 'check', '--release', '/release/candidate.zip']).stdout)
        if checked.get('executed') is not False or not checked['compatibility']['compatible']:
            raise ValueError('unexpected static package check result')
        with zipfile.ZipFile(stage / 'candidate.zip') as archive:
            if json.loads(archive.read('manifest.json'))['definition'] != manifest['definition']:
                raise ValueError('packed definition differs from source')
            if archive.testzip() is not None:
                raise ValueError('invalid ZIP')
        shutil.copyfile(stage / 'candidate.zip', output)
    receipt = dict(schema_version=1, plugin_id=manifest['id'], version=manifest['version'],
                   package_sha256=sha(output), baseline=base['id'], image_id=base['image_id'],
                   sdk_sha256=lock['sdk_sha256'], static_checked=True, runtime_verified=False,
                   runtime=runtime, source_calls=report)
    if args.host:
        receipt['host_sha256'] = args.host_sha256
    write_json(str(output) + '.build.json', receipt)
    print('PLUGIN_CANDIDATE_OK id=' + manifest['id'] + ' version=' + manifest['version'] + ' host_changes=0 runtime_verified=false')


def verify(args):
    package = Path(args.package).resolve()
    # A failed rerun must invalidate any earlier successful receipt.
    Path(str(package) + '.verified.json').unlink(missing_ok=True)
    receipt = read_json(str(package) + '.build.json')
    base = baseline(args.baseline)
    if (receipt['package_sha256'] != sha(package) or receipt['image_id'] != base['image_id']
            or receipt.get('sdk_sha256') != baseline_sdk(base, receipt.get('runtime', 'wasm'))
            or not receipt.get('static_checked')):
        raise ValueError('candidate changed or belongs to a different baseline')
    command = args.workflow
    if command and command[0] == '--':
        command = command[1:]
    if not command:
        raise ValueError('a real workflow test command is required; pack/check is not runtime verification')
    env = dict(os.environ, FLOWPAN_PLUGIN_ZIP=str(package), FLOWPAN_IMAGE_ID=base['image_id'],
               FLOWPAN_BASELINE=str(Path(args.baseline).resolve()))
    before = sha(package)
    run(command, cwd=ROOT, env=env)
    if sha(package) != before:
        raise ValueError('workflow changed the candidate package')
    receipt.update(runtime_verified=True, workflow_command=command)
    write_json(str(package) + '.verified.json', receipt)
    print('PLUGIN_WORKFLOW_OK sha256=' + before + ' image=' + base['image_id'])


def catalog(args):
    package = Path(args.package).resolve()
    base = baseline(args.baseline)
    receipt = read_json(str(package) + '.verified.json')
    if not receipt.get('runtime_verified') or not receipt.get('static_checked'):
        raise ValueError('workflow verification is required before catalog publication')
    runtime = receipt.get('runtime', 'wasm')
    if (receipt['package_sha256'] != sha(package) or receipt['image_id'] != base['image_id']
            or receipt['sdk_sha256'] != baseline_sdk(base, runtime)):
        raise ValueError('verification does not match this package, SDK and baseline')
    if not args.url.startswith('https://'):
        raise ValueError('catalog URL must use HTTPS')
    with zipfile.ZipFile(package) as archive:
        manifest = json.loads(archive.read('manifest.json'))
    if (manifest['id'], manifest['version'], manifest['runtime']['kind']) != (receipt['plugin_id'], receipt['version'], runtime):
        raise ValueError('verification identity differs from package')
    manifest['package'] = dict(url=args.url, sha256=sha(package))
    if not isinstance(args.commit, str) or not re.fullmatch(r'[0-9a-f]{40}', args.commit):
        raise ValueError('commit must be a full SHA')
    manifest['package']['commit_sha'] = args.commit
    write_json(args.out, dict(schema_version=1, name='Flowpan verified plugins', plugins=[manifest]))
    print('PLUGIN_CATALOG_OK source=final_zip checksum=PASS')


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest='command', required=True)
    for name in ('check', 'build', 'verify', 'catalog'):
        cmd = sub.add_parser(name)
        cmd.add_argument('--baseline', type=Path, default=BASELINE)
        if name in ('check', 'build'):
            cmd.add_argument('--plugin', type=Path, required=name == 'build')
            cmd.add_argument('--go', default=os.environ.get('FLOWPAN_GO', 'go'))
        else:
            cmd.add_argument('--package', required=True, type=Path)
        if name == 'check':
            cmd.add_argument('--all', action='store_true')
        if name == 'build':
            cmd.add_argument('--out', required=True, type=Path)
            cmd.add_argument('--host')
            cmd.add_argument('--host-sha256')
        if name == 'verify':
            cmd.add_argument('workflow', nargs=argparse.REMAINDER)
        if name == 'catalog':
            cmd.add_argument('--url', required=True)
            cmd.add_argument('--commit', required=True, help='full 40-character lowercase source commit SHA')
            cmd.add_argument('--out', required=True, type=Path)
    cmd = sub.add_parser('test-modules')
    cmd.add_argument('--go', default=os.environ.get('FLOWPAN_GO', 'go'))
    args = parser.parse_args(argv)
    if args.command == 'check':
        base = baseline(args.baseline)
        paths = sorted((ROOT / 'plugins').rglob('manifest.json')) if args.all else [args.plugin]
        if not paths or any(p is None for p in paths):
            parser.error('select --plugin or --all')
        checked_sdks = set()
        for path in paths:
            directory = path.parent if path.name == 'manifest.json' else path
            m, r = check_plugin(directory, args.baseline, args.go)
            runtime = m['runtime']['kind']
            if runtime in ('wasm', 'python') and runtime not in checked_sdks:
                check_sdk_lock(base=base, runtime=runtime)
                checked_sdks.add(runtime)
            print('PLUGIN_DECLARATIONS_OK id=' + m['id'] + ' calls=' + str(len(r['tools'])) + ' dynamic_review=' + str(len(r['dynamic_calls'])))
    elif args.command == 'test-modules':
        for module in discover_modules():
            print('PLUGIN_MODULE_TEST ' + module.relative_to(ROOT).as_posix(), flush=True)
            for action in ('build', 'vet', 'test'):
                run([args.go, action, './...'], cwd=module)
    else:
        globals()[args.command](args)


if __name__ == '__main__':
    try:
        main()
    except (ValueError, OSError, KeyError, subprocess.CalledProcessError, zipfile.BadZipFile) as exc:
        print('PLUGIN_RELEASE_REJECTED: ' + str(exc), file=sys.stderr)
        sys.exit(1)
