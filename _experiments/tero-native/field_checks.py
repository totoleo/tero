"""Check CLI output against the independently constructed field-order benchmarks."""
import argparse,json,os,shutil,subprocess,sys,tempfile,zipfile
from pathlib import Path
from summary import need,read

lab=Path(__file__).resolve().parent
runs=['even','pad','tail','front','two','seeds']
def args(key,cpu,pair):
    if key=='seeds':
        return ['--cpu',cpu,'--seeds','95141,95311,96823,97771,98243,99523','--batch','52',
                '--rounds','2','--scale','0.005','--writer','both','--unknown','pad','--geometry','wide',
                '--candidate','count','--targets','count','--reuse','100']
    if key=='two':
        return ['--weights','51,28,11,10','--shapes','1,1,1','--batch','113','--workers','2',
                '--cpu',pair,'--targets','bytes','--reuse','0,75','--unknown','tail','--evolve','68',
                '--burst','4','--writer','append','--smoke']
    seed='37547' if key in ('pad','even') else '46663'
    out=['--geometry','even','--candidate','count' if key=='front' else 'guard','--weights','48,24,8,20','--shapes','60,20,20',
         '--batch','1600','--cpu',cpu,'--reuse','0,100','--seeds',seed,'--writer','both' if key=='front' else 'sized','--smoke']
    if key!='even':out+=['--unknown',key]
    return out

def check(folder,source=lab/'raw/controls'):
    a={}
    for key in runs:
        tmp=folder/key
        plan,data=read(tmp)
        opts=json.loads((tmp/'experiment.json').read_text())
        if key in ('seeds','two'):
            need(opts['targets']==('count' if key=='seeds' else 'bytes') and '双目标' in (tmp/'result.html').read_text(),key)
        if key=='seeds':
            import seed_rates
            rows=seed_rates.calculate(plan,data)
            need(not opts['smoke'] and len(data)==1 and len(rows['by-seed'])==108,key)
            for r in rows['seed-summary']:
                need(r['lo']==r['min_gain'] and r['hi']==r['max_gain'] and r['seeds']==6,r)
            need('按种子汇总' in (tmp/'result.html').read_text(),key)
            continue
        need(opts['smoke'] and len(data)==2,(key,'CLI smoke'))
        need(opts.get('unknown','none')=={'even':'none','two':'tail'}.get(key,key),(key,'mode'))
        if key=='front':
            need(opts['candidate']=='count' and plan['versions']=='release8,countRows,append8,appendCount',opts)
        first=next(iter(data))
        seed=next(iter(data[first]))
        x=data[first][seed][0]['info']
        a[key]=x
        if key=='two':
            need(plan['workers']==2 and (x['Evolved'],x['PaddedFrames'],x['MarkedFrames'])==(152,10,22),x)
            continue
        label='Plus20'+{'even':'Even','pad':'Extra','tail':'Tail','front':'Front'}[key]
        directory='signal' if key in ('pad','even') else 'demand'
        _,measured=read(source/directory,allow_partial=True)
        expected=measured[label][seed][0]['info']
        for k in ('Digests','Count','Input','Encoded','Edited','InputP50','InputP95','InputP99','ByType','ByService','Keys'):
            need(x[k]==expected[k],(key,k,x[k],expected[k]))
        need(x['Evolved']==0,x)
        if key!='even':
            need(x['PaddedFrames']==160 and x['MarkedFrames']==(0 if key=='pad' else 320),key)
            need(x['ExtraBytes']==160*16391+(0 if key=='pad' else 7*320),key)
            need('额外嵌套压力测试' in (tmp/'result.html').read_text(),key)
    need(a['even']['Input']+160*16391==a['pad']['Input'],'bytes')
    need(a['tail']['Digests']!=a['front']['Digests'] and a['tail']['Input']==a['front']['Input'],'order')
    resumed=(folder/'resume.log').read_text()
    for entry in ('PASS resume','rejected --candidate','rejected --unknown'):
        need(entry in resumed,entry)
    return '4 matching input hashes, two workers with odd counts, interruption and six-seed summaries'

def launch(dest,cpu,pair):
    from package_simulator import compact
    need(not dest.exists(),'choose a fresh destination')
    with tempfile.TemporaryDirectory() as d:
        tmp=Path(d)
        compact(tmp/'cli.zip',False)
        with zipfile.ZipFile(tmp/'cli.zip') as z:z.extractall(tmp)
        root=tmp/'tero-simulator'
        log=tmp/'records'
        log.mkdir()
        env={k:v for k,v in os.environ.items() if k not in ('E','R','D','GOFLAGS','TERO_MIX_CONFIG','TERO_SIMLAB','TERO_SIM_WORKERS')}
        subprocess.run(['sha256sum','--quiet','-c','SHA256SUMS'],cwd=root,env=env,check=True)
        def call(*items,output=None):
            subprocess.run([sys.executable,'-B',*items],cwd=root,env=env,stdout=output,check=True)
        for k in runs:
            print('CHECK',k,flush=True)
            call('simulate.py',log/k,*args(k,cpu,pair))
        call('check_cli.py',*(log/k for k in runs))
        with (log/'resume.log').open('x') as f:call(lab/'check_resume.py',log/'front',output=f)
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
    else:launch(a.out.resolve(),a.cpu,a.pair)

