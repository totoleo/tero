from pathlib import Path
import sys,os,json,tempfile,shutil,subprocess
from hashlib import sha256
lab=Path.cwd()
sys.path.insert(0,str(lab))
from snapshot import files,digest
from harness import inputs
from summary import write,need,tables,read
from compress_records import compress
import slots
out=lab/'raw/controls/slots'
config=json.loads((out/'plan.json').read_text())
folder=Path(config['root'])
pilot=json.loads((Path(os.environ['D'])/'slots-smoke/builds.json').read_text())
spec=json.loads(json.dumps(pilot))
spec['smoke']=False
for name in ('release8','accepted'):
    tree=files(folder/name)
    true=dict(library=digest({k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}),harness=digest(inputs(tree)))
    for k,v in true.items():need(spec['trees'][name][k]==v,(name,k))
    binary=sha256((folder/'bin'/(name+'.test')).read_bytes()).hexdigest()
    spec['trees'][name]['binary']=binary
for alias in slots.versions:
    sha=sha256((folder/'bin'/(alias+'.test')).read_bytes()).hexdigest()
    need(sha==spec['trees']['release8' if alias.endswith('8') else 'accepted']['binary'],alias)
    spec['binaries'][alias]=sha
if '--prep' in sys.argv:
    for alias in slots.versions:shutil.copyfile(folder/(alias+'.log'),out/(alias+'.log'))
    (out/'builds.json').write_text(json.dumps(spec,indent=2)+'\n')
    print('saved stage data, no timing data changed')
else:
    need(spec==json.loads((out/'builds.json').read_text()),'binary and source proof')
    env=dict(os.environ,TERO_MIX_CONFIG=str(lab/'bench/geometry.json'),GOTOOLCHAIN='local')
    subprocess.run([sys.executable,'-B',lab/'resume.py',out],env=env,check=True)
    for k,rows in tables(*read(out)).items():write(out/(k+'.csv'),rows)
    compress(out)
    write(out/'heap.csv',slots.calculate(out))
    print('PASS all slot batches')
