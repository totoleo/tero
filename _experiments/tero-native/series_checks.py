"""Recreate four timed schedules and mixed-ownership edge cases through the compact CLI."""
import argparse,csv,json,os,shutil,subprocess,sys,tempfile,zipfile
from pathlib import Path
from summary import need,read,write
from list_series import verify

lab=Path(__file__).resolve().parent
names={'natural':0,'alternate':1,'runs8':8,'runs64':64,'mostlyLong':1,'pair':1,'noList':8}

def check(root):
    source=lab/'raw/controls/listorder'
    lines=[line.split() for line in (source/'order.log').read_text().splitlines() if line.startswith('ORDER ')]
    old={r[1]:r[3:] for r in lines if r[2]=='642371'}
    for key,run in names.items():
        folder=root/key
        p,data=read(folder)
        values=verify(p,data)
        cfg=json.loads((folder/'experiment.json').read_text())
        need(cfg['list_run']==run and cfg['smoke'] and '长短列表的相邻变化' in (folder/'result.html').read_text(),key)
        with tempfile.TemporaryDirectory() as tmp:
            f=Path(tmp)/'list-order.csv'
            write(f,values)
            need(values and f.read_bytes()==(folder/f.name).read_bytes(),key)
        if key in ('natural','alternate','runs8','runs64'):
            shape='Feed'+('Cycle'+str(run) if run else '')
            for v in values:
                actual=[str(v[k]) for k in ('short','long','switches','ordered','short_hash','long_hash','other_hash')]
                need(actual==old[shape],(key,shape,actual,old[shape]))
        if key=='mostlyLong':
            need(all(v['long']>v['short']>0 and v['switches']==2*v['short'] for v in values),key)
        if key=='pair':
            need(p['workers']==2 and all(v['reused_switches']==0 for v in values if v['profile']=='TrialR0') and
              any(v['reused_switches']>0 for v in values),key)
        if key=='noList':
            need(all(v['short']==v['long']==v['switches']==0 for v in values),key)
    msg=(root/'resume.log').read_text()
    need('PASS configuration mismatch rejected --list-run' in msg and 'PASS resume' in msg,msg)
    return '4 exact queue and frame hashes, scarce short messages, no lists, two workers, changed order rejected'

def execute(out,cpu,pair):
    from package_simulator import compact
    need(not out.exists(),'use an empty directory')
    with tempfile.TemporaryDirectory() as tmp:
        work=Path(tmp)
        compact(work/'cli.zip',False)
        with zipfile.ZipFile(work/'cli.zip') as z:z.extractall(work)
        root=work/'tero-simulator'
        logs=work/'logs'
        logs.mkdir()
        env={k:v for k,v in os.environ.items() if k not in ('E','R','D','GOFLAGS') and not k.startswith('TERO_')}
        def call(*parts,log=None):
            subprocess.run([sys.executable,'-B',*parts],cwd=root,env=env,stdout=log,check=True)
        subprocess.run(['sha256sum','--quiet','-c','SHA256SUMS'],cwd=root,env=env,check=True)
        for name,run in names.items():
            flags=['--candidate','guard','--batch','1600','--weights','0,1,0,0','--cpu',cpu]
            if name=='mostlyLong':flags=['--candidate','guard','--batch','151','--weights','0,0,1,0','--cpu',cpu]
            if name=='noList':flags=['--candidate','rows','--batch','41','--weights','0,0,0,1','--cpu',cpu]
            if name=='pair':flags=['--candidate','count','--batch','113','--workers','2','--cpu',pair,'--weights','51,28,11,10',
                 '--schema','rpc','--unknown','front','--writer','both','--geometry','varied','--buffer','19','--evolve','60','--burst','4']
            call('simulate.py',logs/name,*flags,'--list-run',str(run),'--seeds','642371','--reuse','0,50,100','--targets','count','--smoke')
        call('check_cli.py',*(logs/name for name in names))
        with (logs/'resume.log').open('w') as f:call(lab/'check_resume.py',logs/'alternate',log=f)
        print('PASS',check(logs))
        shutil.copytree(logs,out)

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('output',type=Path)
    p.add_argument('--check-only',action='store_true')
    p.add_argument('--cpu',default='2')
    p.add_argument('--pair',default='1,2')
    a=p.parse_args()
    if a.check_only:print('PASS',check(a.output))
    else:execute(a.output.resolve(),a.cpu,a.pair)

