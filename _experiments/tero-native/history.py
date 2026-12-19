"""Only use PR #6 on profiles that it can completely decode and validate."""
from create import *
def original():
    repo=Path(os.environ['R'])
    dst=d/'pr6'
    if dst.exists():raise ValueError("pr6 exists")
    shutil.copytree(d/'base',dst)
    cmd=['git','diff','--name-only','22a872f','48957f2','--','internal']
    files=subprocess.check_output(cmd,cwd=repo,text=True).splitlines()
    for name in files:
        if name.endswith('_test.go'):continue
        assert (dst/name).exists()
        content=subprocess.check_output(['git','show','22a872f:'+name],cwd=repo)
        (dst/name).write_bytes(content)
    build('pr6')
    shutil.copyfile(d/'pr6-incompatible.log',e/'raw/pr6-incompatible.log')
if __name__=='__main__':original()
