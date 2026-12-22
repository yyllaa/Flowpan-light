"""Build the resource candidate against the pinned released host."""
from pathlib import Path
import argparse
import json
import sys

parser = argparse.ArgumentParser()
parser.add_argument('--out', type=Path)
args, options = parser.parse_known_args()
root = Path(__file__).resolve().parents[2]
plugin = root / 'plugins/resources/dian'
out = (args.out or root / 'output/resource-plugins').resolve()
manifest = json.loads((plugin / 'manifest.json').read_text(encoding='utf-8-sig'))
archive = out / (manifest['id'] + '-' + manifest['version'] + '.zip')
sys.path.insert(0, str(root / 'tools'))
from plugin_release import main

main(['build', '--plugin', str(plugin), '--out', str(archive), *options])
