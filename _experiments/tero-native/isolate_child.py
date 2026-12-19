"""Separate unusually large map children after successful decode of simple leaves."""
from create import *
import re
body="""
// A pointer into a shared array keeps all its siblings alive. Split out
// large map values while the result is still private. Only scalar leaves
// with one owned string or binary field qualify. They have no initializer
// or nested objects that could retain an address in the original value.
func (p *decProg) isolateLargeChild(ptr unsafe.Pointer) unsafe.Pointer {
    if p.leaf.pc==0 || p.leaf.lenOff==0 {return ptr}
    field:=unsafe.Add(ptr,p.leaf.fieldOff)
    if p.leaf.binary {
        if len(*(*[]byte)(field))<=defaultSlabSize/2 {return ptr}
    } else if len(*(*string)(field))<=defaultSlabSize/2 {return ptr}
    slot:=reflect.NewAt(p.vt,ptr).Elem()
    own:=reflect.New(p.vt)
    own.Elem().Set(slot)
    slot.SetZero()
    return own.UnsafePointer()
}
"""
def prepare(name,from_version='native'):
    if (d/name).exists():raise ValueError(name)
    shutil.copytree(d/from_version,d/name)
    f=d/name/'internal/jit/codec/dec_runtime.go'
    s=f.read_text()
    matches=list(re.finditer(r'consumed, err := runDecode\(vProg, buf\[pos:\], (ep|vp), slab, ',s))
    assert len(matches)==6
    for j in range(len(matches)-1,-1,-1):
        arg=matches[j].group(1)
        idx=s.index('pos += consumed',matches[j].end())
        many='(cnt>1 || block!=nil && block.base!=nil)' if j==0 else 'cnt>1'
        s=s[:idx]+f'if consumed>defaultSlabSize/2 && stash==nil && {many} {{ {arg}=vProg.isolateLargeChild({arg}) }}\n'+s[idx:]
    index=s.index('type mapChildBlock struct')
    index=s.rfind('\n\n',0,index)
    s=s[:index]+body+s[index:]
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
    build(name)
if __name__=='__main__':
    for pair in sys.argv[1:]:prepare(*pair.split(':'))

