"""Maintainer step. Freeze the selected Git commit alongside the fixed lab harness."""
from advance import archive,build,d
from create import shutil,subprocess,os,sys
name=sys.argv[1]
if len(sys.argv)>2:
    commit=sys.argv[2]
    root=archive(name,commit)
    for k in ('simlab_linux_test.go','rpclab_linux_test.go'):
        assert (root/'tests'/k).read_bytes()==(d/'release8/tests'/k).read_bytes()
elif name.endswith("g127"):
    assert subprocess.check_output(['go','env','GOVERSION'],text=True).strip()=='go1.27.5'
    shutil.copytree(d/name[:-4],d/name)
else:raise SystemExit('alias and commit, or previously frozen g127 alias')
build(name)
