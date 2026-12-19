"""Separate an existing public single-pass call from code changes in Tero."""
from create import *
def patch(root):
    f=root/'tests/synthetic_mix_test.go'
    s=f.read_text()
    x=s.index('size := frugal.EncodedSize(obj)',s.index('func (w *simWorker) encode('))
    y=s.index('return n',x)
    s=s[:x]+'''out,err:=frugal.AppendObject(w.buf[:0],obj)
    n:=len(out)
    if err!=nil || n!=want {
        panic(fmt.Sprintf("append %d/%d: %v",n,want,err))
    }
    w.buf=out[:cap(out)]
    '''+s[y:]
    # In the independent validation, decode the actual append output via
    # the reflection reader, both at the hot capacity and on growth.
    start=s.index('return nil',s.index('func simCheckWrite('))
    s=s[:start]+'''for _,capacity:=range []int{size,size+137,0}{
        buf:=make([]byte,capacity+1)
        buf[capacity]=0xDB
        out,err:=frugal.AppendObject(buf[:0:capacity],obj)
        if err!=nil || len(out)!=size || buf[capacity]!=0xDB {
            return fmt.Errorf("append %d/%d (capacity %d): %v",len(out),size,capacity,err)
        }
        dest:=f.newV()
        n,err:=freflect.Decode(out,dest)
        if n!=size || err!=nil || !reflect.DeepEqual(dest,obj){
            return fmt.Errorf("append reference read %d/%d: %v",n,size,err)
        }
    }
    '''+s[start:]
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
if __name__=='__main__':
    for arg in sys.argv[1:]:
        v,src=arg.split(':')
        if not (d/v).exists():
            shutil.copytree(d/src,d/v)
            patch(d/v)
        build(v)
