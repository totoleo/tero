"""Replay the archived field-position cases with alternative output storage, using only the compact runner."""
from pathlib import Path
import argparse,json,os,shutil,subprocess,sys,tempfile,zipfile
from summary import need,read
from field_checks import args
from schema_views import views

lab=Path(__file__).resolve().parent
cases={'empty':('front',0),'fixed':('front',1024),'tiny':('two',17)}

def check(root):
    identities=set()
    for key,(src,cap) in cases.items():
        previous=lab/'raw/controls/fields'/src
        p,before=read(previous)
        folder=root/key
        q,after=read(folder)
        cfg=json.loads((folder/'experiment.json').read_text())
        need(cfg.get('buffer')==cap and cfg['smoke'],key)
        left=json.loads((previous/'identities.json').read_text())
        right=json.loads((folder/'identities.json').read_text())
        html=(folder/'result.html').read_text()
        need('保留最近八条输出' in html and (f'{cap:,} B 的输出缓冲' if cap else '每次从空缓冲开始') in html,key)
        need(p['config']==q['config'] and p['ops']==q['ops'] and before.keys()==after.keys(),key)
        for prof,cohorts in before.items():
            for seed,(m,_,_) in cohorts.items():
                need(after[prof][seed][0]['info']==m['info'],(key,prof,seed))
        for v in set(left)&set(right):
            need(left[v]['library']==right[v]['library'] and left[v]['harness']!=right[v]['harness'],(key,v))
        identities.add(right['append8']['harness'])
    need(len(identities)==len(cases),'storage tests not distinct')
    _,original=read(root/'tiny')
    seen={}
    for view,delta in zip(views,(0,28,28,125)):
        folder=root/view
        plan,obs=read(folder)
        need('解码目标' in (folder/'result.html').read_text() and plan['workers']==2,view)
        for prof,entries in obs.items():
            for seed,(m,_,_) in entries.items():
                a=original[prof][seed][0]['info']
                b=m['info']
                count=a['ByService']['Nested'][0]
                need(count==22 and b['Input']==a['Input']+125*count,(view,'wire'))
                for k in ('Encoded','Edited'):need(b[k]==a[k]+delta*count,(view,k,a[k],b[k],delta,count))
                need(b['LoanHash']==a['LoanHash'] and b['Digests']==seen.setdefault((prof,seed),b['Digests']),(view,'mask'))
    msg=(root/'resume.log').read_text()
    need('PASS configuration mismatch rejected --buffer' in msg and 'PASS resume' in msg,msg)
    return '3 capacities, 4 destination schemas with matched inputs, same ownership, rejected incompatible scratch, valid resume'

def execute(dest,cpu,pair):
    from package_simulator import compact
    need(not dest.exists(),'choose a new directory')
    with tempfile.TemporaryDirectory() as tmp:
        scratch=Path(tmp)
        compact(scratch/'simulator.zip',False)
        with zipfile.ZipFile(scratch/'simulator.zip') as z:z.extractall(scratch)
        cwd=scratch/'tero-simulator'
        log=scratch/'checks'
        log.mkdir()
        env={k:v for k,v in os.environ.items() if k not in ('E','R','D','GOFLAGS','TERO_MIX_CONFIG','TERO_SIMLAB','TERO_SIM_WORKERS')}
        def run(*items,output=None):
            subprocess.run([sys.executable,'-B',*items],cwd=cwd,stdout=output,env=env,check=True)
        subprocess.run(['sha256sum','--quiet','-c','SHA256SUMS'],cwd=cwd,env=env,check=True)
        for key,(src,cap) in cases.items():
            options=args(src,cpu,pair)
            if key=='tiny':options+=['--candidate','guard']
            run('simulate.py',log/key,'--buffer',str(cap),*options)
        for view in views:
            run('simulate.py',log/view,'--buffer','17','--schema',view,'--candidate','count',*args('two',cpu,pair))
        run('check_cli.py',*(log/k for k in [*cases,*views]))
        with (log/'resume.log').open('x') as f:run(lab/'check_resume.py',log/'tiny',output=f)
        print('PASS',check(log))
        shutil.copytree(log,dest)

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',default='2')
    p.add_argument('--pair',default='1,2')
    p.add_argument('--check-only',action='store_true')
    a=p.parse_args()
    if a.check_only:print('PASS',check(a.out))
    else:execute(a.out.resolve(),a.cpu,a.pair)
