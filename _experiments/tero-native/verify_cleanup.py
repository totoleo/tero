"""Check the standalone cleanup against staged PR #8 patches and the exact timed libraries."""
import argparse,io,json,os,tarfile,tempfile
from pathlib import Path
from summary import need
from verify_guard import lab,base,heads,ref,run

branch='fix/tero-list-retention'
parent=heads['fix/tero-reuse-safety']

def check(repo,pack=False):
    with tempfile.TemporaryDirectory() as scratch:
        wd=Path(scratch)
        os.environ.setdefault('D',scratch)
        from snapshot import digest
        git=lambda *args:ref(wd,*args)
        git('init','-q')
        git('fetch','-q','--no-tags',repo,base)
        git('checkout','-q','--detach',base)
        if pack:
            sha=ref(repo,'rev-parse',branch)
            need(ref(repo,'rev-parse',sha+'^')==parent,'parent')
            (lab/'cleanup-head.json').write_text(json.dumps({branch:sha},indent=2)+'\n')
            run(repo,'bundle','create',lab/'list-cleanup.bundle',branch,'^'+parent)
        for archive in ('tero.bundle','list-cleanup.bundle'):
            git('bundle','verify',lab/archive)
            git('fetch','-q','--no-tags',lab/archive,'refs/heads/*:refs/remotes/lab/*')
        sha=json.loads((lab/'cleanup-head.json').read_text())[branch]
        expected=['internal/jit/codec/dec_reuse.go','internal/jit/codec/reuse_rejected_test.go']
        need(git('rev-parse','refs/remotes/lab/'+branch)==sha and git('rev-parse',sha+'^')==parent,'bundle')
        need(git('diff','--name-only',parent,sha).splitlines()==expected,'change scope')
        def apply(name,reverse=False):
            git('apply','--index','--whitespace=error',*(['--reverse'] if reverse else []),lab/(name+'.patch'))
            git('diff','--cached','--check')
            git('diff','--exit-code')
            return git('write-tree')
        def library(tree):
            with tarfile.open(fileobj=io.BytesIO(run(wd,'archive',tree))) as src:
                names={f.name:src.extractfile(f).read() for f in src if f.isfile() and not f.name.startswith(('docs/','tests/'))}
            return digest(names)
        original=git('write-tree')
        first=apply('review-first')
        safe=apply('list-cleanup')
        need(library(safe)==library(sha),'standalone exact code')
        if pack:
            (lab/'review-ready.patch').write_bytes(run(wd,'diff','--binary','--full-index',base,safe))
        need(apply('list-cleanup',True)==first and apply('review-first',True)==original,'reverse')
        need(apply('review-ready')==safe and apply('review-ready',True)==original,'combined patch')
        need(apply('review-first')==first,'first')
        print('PASS baseline, cleanup commit, cumulative review patch and reversal',sha,safe)
        revisions={'safe8':first,'safeClean':safe}
        for patch,left,right in [('performance-after','accepted','acceptedClean'),('performance-guarded','revised','guardClean'),('performance-counted','countRows','countClean')]:
            prior=apply(patch)
            changed=apply('list-cleanup')
            need(apply('list-cleanup',True)==prior and apply(patch,True)==first,patch)
            need(apply('list-cleanup')==safe and apply(patch)==changed,patch)
            need(apply(patch,True)==safe and apply('list-cleanup',True)==first,patch)
            print('PASS both orders of application and reversal',patch,changed)
            revisions[left],revisions[right]=prior,changed
        need(apply('review-first',True)==original,'baseline')
        proofs=json.loads((lab/'raw/controls/cleanup/builds.json').read_text())['sources']
        for key,tree in revisions.items():
            if key=='acceptedClean':continue
            value=library(tree)
            need(value==proofs[key]['library'],(key,value))
            print('LIB',key,value)
        print('PASS sources match the independent retention study')
if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('repo',type=Path)
    p.add_argument('--pack',action='store_true')
    a=p.parse_args()
    check(a.repo.resolve(),a.pack)

