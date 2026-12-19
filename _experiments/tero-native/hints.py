"""Research control only. This intentionally stores copies of short key names."""
from create import *
import re
body="""
// This experimental cache is intentionally not part of the release.
// It retains up to two copied key names per compiled descriptor.
var hintDisabled = new(shortMapKeys)
func (md *mapDesc) outerPair(m map[string]string)(*shortMapKeys,string,string) {
    hint:=md.stableNames.Load()
    if hint!=nil {
        if hint!=hintDisabled {
            if x,ok:=m[hint.first];ok {
                if y,ok:=m[hint.second];ok {return hint,x,y}
            }
            if md.stableMiss.Add(1)>=8 {md.stableNames.CompareAndSwap(hint,hintDisabled)}
        }
        return nil,"",""
    }
    var k1,k2 string
    first:=true
    for k:=range m{
        if first {first=false;k1=k} else {k2=k;break}
    }
    if k1==k2 || len(k1)>16 ||len(k2)>16 {
        md.stableNames.CompareAndSwap(nil,hintDisabled)
        return nil,"",""
    }
    hint=&shortMapKeys{strings.Clone(k1),strings.Clone(k2)}
    md.stableNames.CompareAndSwap(nil,hint)
    return hint,m[k1],m[k2]
}
func (md *mapDesc) shortKeys(m map[string]string, pair *stringMapPair)(*shortMapKeys,string,string){
    if md.inList && pair!=nil {return pair.lookup(m)}
    return md.outerPair(m)
}
"""
def change(v):
    if (d/v).exists():raise ValueError(v)
    shutil.copytree(d/'native',d/v)
    p=d/v/'internal/jit/codec'
    ir=p/'ir.go'
    ir.write_text(ir.read_text().replace('type mapDesc struct {','type mapDesc struct {\n stableNames atomic.Pointer[shortMapKeys]\n stableMiss atomic.Uint32'))
    f=p/'enc_runtime.go'
    s=f.read_text().replace('import (','import (\n "strings"',1)
    marker='md.inList && pair != nil && len(m) == 2'
    assert s.count(marker)==2
    s=s.replace(marker,'len(m)==2').replace('pair.lookup(m); keys != nil','md.shortKeys(m,pair);keys!=nil')
    assert s.count('md.shortKeys(m,pair)')==2
    f.write_text(s+body)
    subprocess.run(['gofmt','-w',ir,f],check=True)
    build(v)
def churn(v,src):
    if (d/v).exists():raise ValueError(v)
    shutil.copytree(d/src,d/v)
    f=d/v/'tests/synthetic_data_test.go'
    key='x.Payload.ID = id'
    s=f.read_text()
    assert s.count(key)==1
    s=s.replace(key,key+"""
        // Keep field widths fixed. Change both key names on every frame.
        x.Base.Extra=map[string]string{fmt.Sprintf("%02x",uint8(id)):"us-east",fmt.Sprintf("%03x",uint64(id)>>8&4095):"prod"}
    """)
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
    build(v)
if __name__=='__main__':
    change('names')
    churn('keynorm','native')
    churn('keyhint','names')

