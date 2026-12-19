"""Verify independent Git trees, including a repository with only the PR #8 history."""
import argparse, json, subprocess, tempfile
from pathlib import Path
here=Path(__file__).resolve().parent

def check(source):
    refs=json.loads((here/"heads.json").read_text())
    review=refs['perf/tero-deep-reuse']
    eager=refs['perf/tero-eager-rows']
    workload=refs['test/tero-synthetic-only']
    varied=refs['test/tero-variable-rows']
    safe=refs['fix/tero-reuse-safety']
    with tempfile.TemporaryDirectory() as temp:
        test=Path(temp)/'repo'
        def git(*args):
            cmd=['git','-c','core.hooksPath=/dev/null','-c','user.name=TeroLab','-c','user.email=lab@localhost','-c','commit.gpgsign=false',*args]
            return subprocess.check_output(cmd,cwd=test,text=True).strip()
        test.mkdir()
        git('init','-q')
        git('fetch','--quiet','--no-tags',source,refs['PR8'])
        git('checkout','--quiet','--detach',refs['PR8'])
        git('bundle','verify',here/'tero.bundle')
        git('fetch','--quiet','--no-tags',here/'tero.bundle','refs/heads/*:refs/remotes/lab/*')
        for ref,sha in refs.items():
            if ref=="PR8":continue
            assert git("rev-parse","refs/remotes/lab/"+ref)==sha
            git("merge-base","--is-ancestor",refs["PR8"],sha)
        print('PASS Git bundle with seven exact branch heads and PR #8 prerequisite')
        production=['internal/jit/codec/'+p for p in ('dec_reuse.go','dec_reuse_leaf_rows.go','dec_reuse_rows.go','dec_runtime.go')]
        def library_changes(commit):
            changes=git('diff','--name-only',refs['PR8'],commit).splitlines()
            return sorted(x for x in changes if not (x.endswith('_test.go') or x in ('docs/synthetic-workloads.md','tests/synthetic_mix.json')))
        if library_changes(varied)!=sorted(production) or library_changes(eager)!=sorted(production):
            raise ValueError('Unexpected library, dependency or public API change')
        if library_changes(workload):raise ValueError('workload patch changes library')
        print('PASS public surface and module files untouched, only four internal decoder files differ')
        git('apply','--index','--whitespace=error',here/'review-first.patch')
        tree=git('write-tree')
        assert git('rev-parse',safe+':internal')==git('rev-parse',tree+':internal')
        for k in ('docs','tests'):
            assert git('rev-parse',workload+':'+k)==git('rev-parse',tree+':'+k)
        git('diff','--cached','--check')
        git('apply','--index','--whitespace=error',here/'performance-after.patch')
        assert git('write-tree')==git('rev-parse',varied+'^{tree}')
        git('apply','--index','--reverse',here/'performance-after.patch')
        assert git('write-tree')==tree
        git('apply','--index','--reverse',here/'review-first.patch')
        assert git('write-tree')==git('rev-parse',refs['PR8']+'^{tree}')
        git('apply','--index','--whitespace=error',here/'safety.patch',here/'synthetic-only.patch')
        assert git('write-tree')==tree
        print('PASS review-first.patch combines four fixes and the full benchmark',tree)
        print('PASS performance-after.patch reproduces',varied[:7],'including reversal')
        versions=[('fixes.patch','a508055',True),('native.patch','ab77d87',True),
                  ('with-workload.patch','ab77d87',False),('patches','ab77d87',False),
                  ('safety.patch',safe,True),('review-code.patch',review,True),
                  ('review.patch',review,False),('series',review,False),
                  ('eager-code.patch',eager,True),('eager.patch',eager,False),
                  ('eager-series',eager,False),('complete.patch',varied,False),('all-series',varied,False),
                  ('synthetic-only.patch',workload,False),('bench-series',workload,False)]
        for patch,target,onlycode in versions:
            git("checkout","--quiet","--force","--detach",refs["PR8"])
            if patch in ('patches','series','eager-series','all-series','bench-series'):
                files=sorted((here/'patches').glob('*.patch'))
                assert len(files)==5
                if patch=='series':
                    files+=sorted((here/'next').glob('*.patch'))[:4]
                    assert len(files)==9
                if patch in ('eager-series','all-series'):
                    files+=sorted((here/'next').glob('*.patch'))
                    assert len(files)==15
                if patch=='all-series':files.append(here/'16-geometry.patch')
                if patch=='bench-series':
                    files=[files[0],here/'next/07-apache-interop.patch',here/'next/08-reuse-edit.patch',here/'16-geometry.patch']
                git('am','-q',*files)
            else:
                git('apply','--check','--index','--whitespace=error',here/patch)
                git('apply','--index','--whitespace=error',here/patch)
            if target==workload:
                git('diff','--cached','--exit-code',refs['PR8'],'--','.',':!docs',':!tests')
                git('diff','--cached','--exit-code',varied,'--','docs','tests')
            sub=['internal'] if onlycode else []
            git('diff','--cached','--exit-code',target,'--',*sub)
            git('diff','--exit-code')
            if not onlycode:
                assert git('write-tree')==git('rev-parse',target+'^{tree}')
            else:
                assert all(x.startswith('internal/') for x in git('diff','--cached','--name-only').splitlines())
            git('diff','--cached','--check')
            if patch=='eager.patch':
                git('apply','--index','--whitespace=error',here/'geometry.patch')
                assert git('write-tree')==git('rev-parse',varied+'^{tree}')
                git('diff','--cached','--check')
                git('apply','--reverse','--index',here/'geometry.patch')
                print('PASS geometry.patch after eager.patch including reversal')
            if patch in ('with-workload.patch','review.patch','eager.patch'):
                for experiment in ('lab-large-map-values.patch','lab-string-prefix.patch'):
                    git('apply','--check','--index','--whitespace=error',here/experiment)
                    git('apply','--index','--whitespace=error',here/experiment)
                    git('diff','--cached','--check')
                    git('apply','--index','--reverse',here/experiment)
                    print('PASS',experiment,'after',patch,'including reversal')
                assert git('write-tree')==git('rev-parse',target+'^{tree}')
            print('PASS',patch,'based on 64e56ed matches',target[:7],sub or '[complete tree]')
if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('repository',type=Path,help='local Tero checkout containing 64e56ed')
    check(p.parse_args().repository.resolve())

