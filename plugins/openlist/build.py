"""Build against the declared immutable Flowpan host baseline."""
from pathlib import Path
import sys
plugin = Path(__file__).resolve().parent
sys.path.insert(0, str(plugin.parents[2] / 'tools'))
from plugin_release import main
main(['build', '--plugin', str(plugin), *sys.argv[1:]])
