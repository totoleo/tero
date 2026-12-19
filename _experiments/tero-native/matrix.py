"""Run correctness checks serially. A separate temporary cache per toolchain limits disk use."""
from pathlib import Path
import argparse,os,shutil,subprocess,tempfile
def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('repo',type=Path)
    parser.add_argument('logs',type=Path)
    parser.add_argument('--ready',type=Path,help='also test the cumulative review patch in this separate output folder')
    parser.add_argument('--encoders',type=Path,help='test the separate encoder patches on the same toolchains')
    parser.add_argument('--empty',type=Path,help='check isolated append with an empty destination, then combine with fixes')
    parser.add_argument('--decay',type=Path,help='check the optional age limit for unused append capacity')
    parser.add_argument('sets',nargs='+',help='path to compiler, then comma-separated suite names, e.g. go:vet,jit,race')
    args=parser.parse_args()
    work=Path(__file__).resolve().parent
    args.logs.mkdir(parents=True,exist_ok=True)
    fails=[]
    for job in args.sets:
        path,tests=job.split(':',1)
        go=Path(shutil.which(path)).resolve()
        env=dict(os.environ,PATH=str(go.parent)+os.pathsep+os.environ['PATH'],GOTOOLCHAIN='local')
        env.pop('GOROOT',None)
        version=subprocess.check_output([go,'env','GOVERSION'],env=env,text=True).strip()
        versions=args.logs/version
        versions.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(prefix='matrix-') as td:
            env['GOCACHE']=str(Path(td)/'cache')
            env['GOTMPDIR']=td
            for suite in tests.split(','):
                print('checking',version,suite,flush=True)
                dest=versions/suite
                if dest.exists():raise SystemExit('Use a fresh log directory '+str(dest))
                cmd=['bash',work/'validate.sh',args.repo.resolve(),dest.resolve(),suite]
                r=subprocess.run(cmd,env=env)
                if r.returncode:fails.append((version,suite,r.returncode))
            if args.ready:
                import ready_check
                ready_check.check(args.repo.resolve(),args.ready.resolve(),env)
            if args.encoders:
                import encoder_review
                encoder_review.check(args.repo.resolve(),args.encoders.resolve(),env)
            if args.empty:
                import empty_review
                empty_review.check(args.repo.resolve(),args.empty.resolve(),env)
            if args.decay:
                import decay_check
                decay_check.check(args.repo.resolve(),args.decay.resolve(),env)
    if fails:raise SystemExit(str(fails))
if __name__=='__main__':main()
