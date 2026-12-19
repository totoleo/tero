"""Prepare two independently reviewable stages in a disposable Git repository."""
import json,subprocess,sys,tempfile
from pathlib import Path
e=Path(__file__).resolve().parent

def split(source):
    refs=json.loads((e/'heads.json').read_text())
    base=refs['PR8']
    final=refs['test/tero-variable-rows']
    with tempfile.TemporaryDirectory() as tmp:
        def git(*args):
            return subprocess.check_output(['git','-c','core.hooksPath=/dev/null',*args],cwd=tmp)
        git('init','--quiet')
        git('fetch','--quiet','--no-tags',source,base)
        git('fetch','--quiet','--no-tags',e/'tero.bundle','refs/heads/*:refs/remotes/lab/*')
        git('checkout','-q','--detach',base)
        git('apply','--index','--whitespace=error',e/'synthetic-only.patch',e/'safety.patch')
        git('diff','--cached','--check')
        middle=git('write-tree').decode().strip()
        paths=git('diff','--name-only',middle,final).decode().splitlines()
        if not paths or any(not x.startswith('internal/jit/codec/') for x in paths):raise ValueError(paths)
        for name,a,b in [('review-first',base,middle),('performance-after',middle,final)]:
            (e/(name+'.patch')).write_bytes(git('diff','--binary','--full-index',a,b))
            print(name,a,b)
        git('apply','--index','--whitespace=error',e/'performance-after.patch')
        if git('write-tree')!=git('rev-parse',final+'^{tree}'):raise ValueError('tree mismatch')

if __name__=='__main__':split(Path(sys.argv[1]).resolve())
