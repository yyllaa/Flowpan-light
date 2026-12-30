"""Build the standalone Wopan package using its pinned Flowpan SDK."""
import argparse
from pathlib import Path
import shutil
import sys
import tempfile

plugin = Path(__file__).resolve().parent
parser = argparse.ArgumentParser()
parser.add_argument('--out', required=True)
args, options = parser.parse_known_args()

# Restore the release module layout so the scanner sees only provider code.
with tempfile.TemporaryDirectory(prefix='wopan-build-') as temp:
    root = Path(temp) / 'flowpan'
    shutil.copytree(plugin / '.sdk', root)
    source = root / 'plugins/storage/wopan'
    shutil.copytree(plugin, source, ignore=shutil.ignore_patterns(
        '.sdk', 'go.mod', '__pycache__', '*.zip', '*.wasm', '*.exe'))
    sys.path.insert(0, str(root / 'tools'))
    from plugin_release import main

    main(['build', '--plugin', str(source), '--out', args.out, *options])
