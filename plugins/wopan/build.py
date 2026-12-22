"""Build the plugin candidate against the pinned released host."""
from pathlib import Path
import argparse
import sys

parser = argparse.ArgumentParser()
parser.add_argument('--out', required=True)
args, options = parser.parse_known_args()
plugin = Path(__file__).resolve().parent
sys.path.insert(0, str(plugin.parents[1] / 'tools'))
from plugin_release import main

main(['build', '--plugin', str(plugin), '--out', args.out, *options])
