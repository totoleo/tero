"""Check fixed copies with initialized scratch bytes and varied payload distributions."""
from create import *
import json
shapes="""
                if name=="WordsSparse" || name=="WordsEdge" || name=="WordsSpill" || name=="WordsTiny" {
                    row:=obj.(*ArchPrimAndStringSlices)
                    switch name{
                    case "WordsSparse":
                        // Same number of entries and same bytes. Keep one in every three nonempty.
                        for i:=0;i+2<len(row.Strings);i+=3{
                            row.Strings[i]+=row.Strings[i+1]+row.Strings[i+2]
                            row.Strings[i+1],row.Strings[i+2]="",""
                        }
                    case "WordsEdge":
                        sizes:=[]int{0,1,31,32,33,63,64,65,66,127,128,129}
                        for i:=range row.Strings{row.Strings[i]=strings.Repeat(string(byte('a'+i%26)),sizes[(i+start)%len(sizes)])}
                    case "WordsSpill":
                        row.Strings[len(row.Strings)/3]=strings.Repeat("B",2049)
                    case "WordsTiny":
                        for i,v:=range row.Strings{row.Strings[i]=v[:len(v)%5]}
                    }
                }
"""
def copy(v,width):
    p=d/v
    shutil.copytree(d/'f64',p)
    f=p/'internal/jit/codec/dec_runtime.go'
    s=f.read_text()
    s=s[:s.index('func fillStringPrefix(')].replace('} else if cnt >= 8 && !slab.reusable {','} else if cnt > '+str(width//4)+' && !slab.reusable {')
    t=(e/'cases/prefix.go.txt').read_text().replace('WIDTH',str(width)).replace('TAIL',str(width//4))
    f.write_text(s+t)
    subprocess.run(['gofmt','-w',f],check=True)
    build(v)
def varied(v,src):
    p=d/v
    shutil.copytree(d/src,p)
    f=p/'tests/synthetic_data_test.go'
    s=f.read_text()
    marker='obj := simObject(kind, mode, r)'
    assert s.count(marker)==1
    f.write_text(s.replace(marker,marker+shapes))
    subprocess.run(['gofmt','-w',f],check=True)
    build(v)
if __name__=='__main__':
    copy('wipe64',64)
    copy('wipe32',32)
    for v,src in [('altbase','native'),('alt64','wipe64'),('alt32','wipe32')]:
        varied(v,src)

