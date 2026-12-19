"""Check refusal of unsupported inputs and verify that no Go or Tero source file was changed."""
from hashlib import sha256
from pathlib import Path
from tempfile import TemporaryDirectory
import argparse,json,os,shutil,subprocess,sys
from overlay import SOURCES
p=argparse.ArgumentParser(description=__doc__)
p.add_argument('repo',type=Path)
p.add_argument('--other-go',type=Path,help='older Go bin directory')
args=p.parse_args()
root=args.repo.resolve()
here=Path(__file__).resolve().parent
goroot=Path(subprocess.check_output(['go','env','GOROOT'],text=True).strip())
paths=[goroot/'src'/path for path in SOURCES]+[root/'internal/jit/codec/enc_runtime.go']
def digests(): return [sha256(path.read_bytes()).hexdigest() for path in paths]
def run(repo,dest,part=None,**env):
    req=[sys.executable,here/'overlay.py',repo,dest,'--tests']
    proc=subprocess.run(req,env=dict(os.environ,**env),stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True)
    if part:
        if proc.returncode==0 or part not in proc.stdout or dest.exists():raise ValueError(proc.stdout)
        print('Rejected',part)
    else:
        if proc.returncode!=0:raise ValueError(proc.stdout)
        data=json.loads((dest/'overlay.json').read_text())['Replace']
        if len(data)!=6:raise ValueError(str(data.keys()))
        for source,body in data.items():
            if source!=str(paths[-1]) and Path(source).exists():raise ValueError(source)
            if Path(body).parent!=dest.resolve() or not Path(body).is_file():raise ValueError(body)
        print('Verified six replacement files, including the optional tests')
before=digests()
with TemporaryDirectory() as tmp:
    t=Path(tmp)
    run(root,t/'good')
    run(root,t/'arch','Unsupported toolchain',GOARCH='386')
    run(root,t/'target','Unsupported toolchain',GOOS='windows',GOARCH='amd64')
    run(root,t/'flags','Unsupported toolchain',GOFLAGS='-overlay='+str(t/'good/overlay.json'))
    run(root,root/'would-change-source','outside Go and Tero')
    run(root,goroot/'would-change-source','outside Go and Tero')
    if args.other_go:
        run(root,t/'version','Unsupported toolchain',PATH=str(args.other_go)+os.pathsep+os.environ['PATH'],GOTOOLCHAIN='local')
    changed=t/'different'
    codec=changed/'internal/jit/codec'
    codec.mkdir(parents=True)
    shutil.copy(root/'go.mod',changed/'go.mod')
    (codec/'enc_runtime.go').write_text(paths[-1].read_text()+'\n')
    run(changed,t/'modified','Unreviewed source')
if digests()!=before:raise ValueError('Source mutation')
print('Original hashes match after every test')
