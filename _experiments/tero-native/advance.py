"""Prepare the committed eager decoder and variants for row-capacity release."""
from create import *
import tempfile
def archive(name,commit):
    root=d/name
    root.mkdir()
    with tempfile.TemporaryDirectory(dir=d) as td:
        arc=Path(td)/'snap.tar'
        subprocess.run(['git','archive','--format=tar','--output',arc,commit],cwd=os.environ['R'],check=True)
        subprocess.run(['tar','-xf',arc,'-C',root],check=True)
    for f in ['simlab_linux_test.go','rpclab_linux_test.go']:
        shutil.copyfile(e/'bench'/f,root/'tests'/f)
    return root
def rotate(root,mode):
    f=root/'internal/jit/codec/dec_reuse_rows.go'
    s=f.read_text()
    m='if len(m) <= maxRowMapEntries {'
    assert s.count(m)==1
    if mode=='all':s=s.replace(m,'if len(m)<=maxRowMapEntries && s.gen%64!=0 {')
    else:
        x=s.index('// A cleared Go map')
        y=s.index('\n\t\t}',x)
        s=s[:x]+'''
        raw:=*(*unsafe.Pointer)(unsafe.Pointer(&tables[i]))
        if raw==nil || len(m)>maxRowMapEntries {continue}
        // Stagger the replacement of retained maps without storing a
        // pointer or a fingerprint past the current call.
        h:=uintptr(raw)>>4
        if s.gen>4 && (h^(h>>10)^uintptr(s.gen))&63==0{continue}
        harvestMap(r.table,raw,s,depth+1)'''+s[y:]
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
if __name__=='__main__':
    if not (d/'eager').exists():
        archive('eager','436b9ec')
    build('eager')
    for v,how in [('rotateRows','all'),('staggerRows','stagger')]:
        if not (d/v).exists():
            shutil.copytree(d/'eager',d/v)
            rotate(d/v,how)
        build(v)

