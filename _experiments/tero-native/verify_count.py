"""Verify the separate count-based recovery branch and reproduce its exact tested library."""
from pathlib import Path
import argparse, io, json, os, tarfile, tempfile
from summary import need
from verify_guard import lab, base, old, ref, run

branch='perf/tero-row-count'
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
            new=ref(repo,'rev-parse',branch)
            need(ref(repo,'rev-parse',new+'^')==old,'expected base')
            (lab/'count-head.json').write_text(json.dumps({branch:new},indent=2)+'\n')
            run(repo,'bundle','create',lab/'row-count.bundle',branch,'^'+old)
        for archive in ('tero.bundle','row-count.bundle'):
            git('bundle','verify',lab/archive)
            git('fetch','-q','--no-tags',lab/archive,'refs/heads/*:refs/remotes/lab/*')
        new=json.loads((lab/'count-head.json').read_text())[branch]
        need(git('rev-parse','refs/remotes/lab/'+branch)==new and git('rev-parse',new+'^')==old,new)
        prod=['internal/jit/codec/'+name+'.go' for name in ['dec_reuse','dec_reuse_leaf_rows','dec_reuse_rows','dec_runtime']]
        need(git('diff','--name-only',old,new).splitlines()==prod+['internal/jit/codec/reuse_demand_test.go'],'changed files')
        need([n for n in git('diff','--name-only',base,new).splitlines() if not n.endswith('_test.go') and
              not n.startswith(('tests/','docs/'))]==prod,'public files changed')
        def apply(name,rev=False):
            git('apply','--index','--whitespace=error',*(['--reverse'] if rev else []),lab/name)
            git('diff','--cached','--check')
            git('diff','--exit-code')
            return git('write-tree')
        previous=apply('review-first.patch')
        tree=git('rev-parse',new+'^{tree}')
        if pack:
            for name,src in [('performance-counted.patch',previous),('row-count.patch',old)]:
                (lab/name).write_bytes(run(wd,'diff','--binary',src,new))
        need(apply('performance-counted.patch')==tree and apply('performance-counted.patch',True)==previous,'stage 2')
        prior=git('rev-parse',old+'^{tree}')
        need(apply('performance-after.patch')==prior,'original candidate')
        need(apply('row-count.patch')==tree and apply('row-count.patch',True)==prior,'incremental')
        need(apply('performance-after.patch',True)==previous and
             apply('review-first.patch',True)==git('rev-parse',base+'^{tree}'),'baseline')
        print('PASS staged patches and reverse application',tree)
        actual={}
        for v,sha in [('release8',base),('countRows',new)]:
            with tarfile.open(fileobj=io.BytesIO(run(wd,'archive',sha))) as archive:
                lib={m.name:archive.extractfile(m).read() for m in archive if m.isfile() and not m.name.startswith(('tests/','docs/'))}
            actual[v]={'commit':sha,'library':digest(lib)}
            print('LIB',sha,actual[v]['library'],v)
        need(actual['release8']==json.loads((lab/'guard-proof.json').read_text())['release8'],'reference')
        for stage in ['controls/demand','controls/challenge','replication/go126','replication/go127']:
            record=lab/'raw'/stage/'builds.json'
            if stage=='controls/demand' or record.exists():
                for v,spec in json.loads(record.read_text())['sources'].items():
                    if v in actual:need(spec['library']==actual[v]['library'],(v,stage))
        if pack:(lab/'count-proof.json').write_text(json.dumps(actual,indent=2)+'\n')
        need(json.loads((lab/'count-proof.json').read_text())==actual,'count proof')
        print('PASS exact count candidate and tested libraries')
if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('repo',type=Path)
    p.add_argument('--pack',action='store_true')
    a=p.parse_args()
    check(a.repo.resolve(),a.pack)
