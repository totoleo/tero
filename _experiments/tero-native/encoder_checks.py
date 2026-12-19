"""Verify encoder-only options in a fresh portable archive without using a local Tero tree."""
from pathlib import Path
import argparse,json,os,shutil,subprocess,sys,tempfile,zipfile
import patch_choices
from summary import need,read

lab=Path(__file__).resolve().parent
cases={'width':'append','deep':'both','payload':'sized'}

review_cases={'ready':'sized','guarded':'append','counted':'sized','empty':'append','combined':'both'}

def check(root,review=False):
    expected=review_cases if review else cases
    original=None
    for name,writer in expected.items():
        folder=root/name
        p,data=read(folder)
        options=json.loads((folder/'experiment.json').read_text())
        ids=json.loads((folder/'identities.json').read_text())
        need(options['smoke'] and options['candidate']==name and options['writer']==writer and options['buffer']==0,name)
        page=(folder/'result.html').read_text()
        note='仅修改编码' if name in patch_choices.encoder_only else '含五项存储修复'
        need(note in page and patch_choices.labels[name] in page,name)
        if review:need(options.get('schema')=='rpc' and options.get('unknown')=='front',name)
        patch_choices.verify(name,options['heads'],ids)
        common={prof:[meta['info'] for meta,_,_ in obs.values()] for prof,obs in data.items()}
        if original is None:original=common
        need(original==common and len(common)==2 and p['rounds']==2,name)
    log=(root/'resume.log').read_text()
    need('PASS configuration mismatch rejected encoder' in log and 'PASS resume' in log,'resume')
    if review:return '5 review choices including completed patches and standalone empty append'
    return '3 standalone encoder changes on matching bytes, output ownership and recovery'

def execute(output,cpu,review=False):
    expected=review_cases if review else cases
    from package_simulator import compact
    need(not output.exists(),'use fresh path')
    with tempfile.TemporaryDirectory() as temp:
        work=Path(temp)
        compact(work/'enc.zip',False)
        with zipfile.ZipFile(work/'enc.zip') as z:z.extractall(work)
        root=work/'tero-simulator'
        results=work/'results'
        results.mkdir()
        env={k:v for k,v in os.environ.items() if k not in ('E','R','D','GOFLAGS') and not k.startswith('TERO_')}
        def call(*cmd,log=None):
            subprocess.run([sys.executable,'-B',*cmd],cwd=root,env=env,stdout=log,check=True)
        subprocess.run(['sha256sum','--quiet','-c','SHA256SUMS'],cwd=root,env=env,check=True)
        for case in expected:
            cmd=['simulate.py',results/case,'--candidate',case,'--batch','160','--weights','51,28,11,10',
                 '--shapes','50,30,20','--geometry','wide','--buffer','0','--cpu',cpu,'--seeds','1218221',
                 '--reuse','0,100','--smoke']
            if case in ('deep','combined'):cmd+=['--writer','both']
            if case=='guarded':cmd+=['--writer','append']
            if review:cmd+=['--schema','rpc','--unknown','front']
            call(*cmd)
        call('check_cli.py',*(results/k for k in expected))
        with (results/'resume.log').open('w') as log:
            call(lab/'check_resume.py',results/('empty' if review else 'width'),log=log)
        print('PASS',check(results,review))
        shutil.copytree(results,output)

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--check-only',action='store_true')
    p.add_argument('--review',action='store_true')
    p.add_argument('--cpu',default='2')
    a=p.parse_args()
    if a.check_only:print('PASS',check(a.out,a.review))
    else:execute(a.out.resolve(),a.cpu,a.review)
