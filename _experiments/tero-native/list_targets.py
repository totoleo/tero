"""Optional caller policy for the archetype with one list<struct> field. Only changes the synthetic benchmark."""
from pathlib import Path
import subprocess
from summary import need
lab=Path(__file__).resolve().parent

def install(repo,mode):
    def sub(s,a,b):
        need(s.count(a)==1,a)
        return s.replace(a,b)
    source=repo/'tests/synthetic_mix_test.go'
    s=source.read_text()
    s=sub(s,'type simReuse struct {','type simReuse struct {\n spare any\n large bool')
    s=sub(s,'&simReuse{frugal.NewReusableDecoder(), f.newV()}','&simReuse{d:frugal.NewReusableDecoder(),v:f.newV()}')
    s=sub(s,'n, err = target.d.DecodeObject(raw, target.v)','selectListTarget(f,target)\n n, err = target.d.DecodeObject(raw, target.v)')
    s=sub(s,'n, err := r.d.DecodeObject(f.wire, r.v)','selectListTarget(f,r)\n n, err := r.d.DecodeObject(f.wire, r.v)')
    source.write_text(s)
    out=source.parent/'synthetic_list_target_test.go'
    body=(lab/'cases/list_target_test.go.txt').read_text()
    if mode is None:
        body+='\nvar listMode = activeListTarget()\n'
    else:
        need(mode in ('bytes','count'),mode)
        body+='\nconst listMode = "'+mode+'"\n'
    out.write_text(body)
    subprocess.run(['gofmt','-w',source,out],check=True)
