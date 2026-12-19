"""Verify the complete five-fix patch and its regression test on a named Go toolchain."""
import argparse,os,subprocess,tempfile
from pathlib import Path
from summary import need
from verify_guard import ref,base,lab

tree='960a3d270d9b3bde2d67bbe11245921fe232bbf1'
compilers=('go1.20.14','go1.26.12','go1.27.5')
probe='TestReuseRejectedStringRows'

def verify(folder,version):
    need((folder/'version.txt').read_text().split()==[version,base,tree],version)
    before=(folder/'before.log').read_text()
    need('--- FAIL: '+probe+' ' in before and 'collision: rejected element still holds the old row' in before,before[-700:])
    for role in ('root','tests'):
        lines=(folder/(role+'.log')).read_text().splitlines()
        need(any(x.startswith('ok') for x in lines) and not any('FAIL' in x for x in lines),role)
    def passed(name,test):
        lines=(folder/(name+'.log')).read_text().splitlines()
        need('PASS' in lines and any(x.startswith('--- PASS: '+test+' ') for x in lines),(name,test))
        return lines
    passed('storage',probe)
    for mode in ['jit','reflect']:
        log=passed(mode,'TestAPIContract_Backend')
        need(sum(x.strip().startswith('--- PASS: TestApacheContainerInterop/') for x in log)==17,(mode,version))
    if version=='go1.26.12':
        passed('arm64',probe)
        need((folder/'vet.log').read_text()=='','vet-codec')
    need((folder/'passed.txt').read_text()=='OK\n','suite')

def check(repo,root,env):
    env={k:v for k,v in env.items() if not k.startswith('TERO_') and k not in ('GOFLAGS','GOROOT')}
    env.update(FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit',GOTOOLCHAIN='local')
    version=subprocess.check_output(['go','env','GOVERSION'],env=env,text=True).strip()
    dest=root/version
    if (dest/'passed.txt').exists():
        verify(dest,version)
        return
    dest.mkdir(parents=True,exist_ok=True)
    print('Checking cumulative fix and reproducing dropped row',version,flush=True)
    with tempfile.TemporaryDirectory() as temp:
        p=Path(temp)
        git=lambda *args:ref(p,*args)
        git('init','-q')
        git('fetch','-q','--no-tags',repo,base)
        git('checkout','-q','--detach',base)
        def apply(name,*opts):
            git('apply','--index','--whitespace=error',*opts,lab/(name+'.patch'))
            git('diff','--cached','--check')
        def test(key,args,path=p,environment=env,negative=False):
            log=dest/(key+'.log')
            with log.open('w') as f:
                result=subprocess.run(args,cwd=path,env=environment,stdout=f,stderr=subprocess.STDOUT)
            if (result.returncode==0)==negative:
                raise RuntimeError((key,log.read_text()[-1024:]))
        flags=['go','test','-mod=readonly','-count=1','-timeout=5m','-gcflags=all=-d=checkptr=2']
        apply('review-first')
        only='--include=internal/jit/codec/reuse_rejected_test.go'
        apply('list-cleanup',only)
        test('before',flags+['-run','^'+probe+'$','-v','./internal/jit/codec'],negative=True)
        apply('list-cleanup','-R',only)
        apply('review-first','-R')
        need(git('write-tree')==git('rev-parse',base+'^{tree}'),'reversal')
        apply('review-ready')
        need(git('write-tree')==tree,'cumulative result')
        (dest/'version.txt').write_text(f'{version}\n{base}\n{tree}\n')
        test('storage',flags+['-v','-run','^Test(Reus|LargeString)','./internal/jit/codec'])
        test('root',flags+['./...'])
        test('tests',flags+['./...'],p/'tests')
        for name,choice in [('jit','0'),('reflect','1')]:
            test(name,flags+['-v','-run','^Test(APIContract_Backend|ApacheContainerInterop)$','.'],p/'tests',
                dict(env,FRUGAL_NO_JIT=choice,FRUGAL_CONTRACT_BACKEND=name))
        if version=='go1.26.12':
            test('vet',['go','vet','-mod=readonly','./internal/jit/codec'])
            arm=dict(env,GOOS='linux',GOARCH='arm64',CGO_ENABLED='0')
            test('arm64-build',flags+['-c','-o',p/'arm64.test','./internal/jit/codec'],p,arm)
            test('arm64',[env.get('QEMU','qemu-aarch64'),p/'arm64.test','-test.v','-test.run','^Test(Reus|LargeString)','-test.timeout=8m'],p,arm)
        git('diff','--exit-code')
        (dest/'passed.txt').write_text('OK\n')
        try:verify(dest,version)
        except Exception:
            (dest/'passed.txt').unlink()
            raise
        print('PASS before, after, checkptr and Apache',version,flush=True)

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('repo',type=Path)
    p.add_argument('root',type=Path)
    a=p.parse_args()
    check(a.repo.resolve(),a.root.resolve(),dict(os.environ))

