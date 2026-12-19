"""Stress row reuse across the slice and map budgets. Generate everything locally."""
from create import *
import json
dims = {f"Width{n}":(n,1,2) for n in [1,4,16,64,128,240,255,256,257,320,512,1024]}
dims.update({f"Row{n}":((64//n if n<=64 else 1),n,2) for n in [4,16,64,512,513]})
dims.update({f"Keys{n}":(64,1,n) for n in [0,1,3,8,9,16]})
dims["Jitter"]=(0,1,2)
dims["Ragged"]=(64,0,2)
setup = '''
func curveGroups(r *rand.Rand, profile, mode string, frame int, obj *simGroups) {
    outer, length, keys := 64,1,2
    switch profile {
    DIMENSIONS
    default: return
    }
    if outer==0 {outer=[]int{1,4,16,64,128,256,257,512}[frame%8]}
    obj.Rows=make(map[int32][]map[string]string,outer)
    for i:=0; i<outer; i++ {
        n:=length
        if n==0 {n=[]int{1,1,1,1,2,3,5,12}[r.Intn(8)]}
        row:=make([]map[string]string,n)
        for j:=range row {
            token:=simText(r,4+r.Intn(29))
            idx:=i*n+j
            m:=simAttrs(mode,idx,token)
            if keys<2 {
                m=make(map[string]string)
                if keys==1 {m["cat"]=token}
            } else if keys>2 {
                for a:=2;a<keys;a++ {m[fmt.Sprintf("v%03d",a)]=token}
            }
            row[j]=m
        }
        obj.Rows[int32(i-outer/2)]=row
    }
}
'''

def curve(name,src,partial=False):
    target=d/name
    shutil.copytree(d/src,target)
    f=target/'tests/synthetic_data_test.go'
    s=f.read_text()
    cases=['case "%s": outer,length,keys=%d,%d,%d'%(nm,*v) for nm,v in dims.items()]
    m='obj := simObject(kind, mode, r)'
    assert s.count(m)==1
    s=s.replace(m,m+'\n if x,ok:=obj.(*simGroups);ok {curveGroups(r,name,mode,i-start,x)}')+setup.replace('DIMENSIONS','\n'.join(cases))
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
    if partial:
        f=target/'internal/jit/codec/dec_reuse.go'
        s=f.read_text()
        a=s.index('if !stash.skipRows && depth+1')
        b=s.index('case reuseMapStrListStr:',a)
        f.write_text(s[:a]+'''
        // The map temporarily owns all its rows. Reserve one slot for the
        // outer map before considering the inner maps, even at saturation.
        if keepMap {stash.pushMap(mi.rtKey,raw)}
        if !stash.skipRows && depth+1<maxHarvestDepth {
            visits:=0
            for _,row:=range m {
                if visits>=maxStashSlices || stash.totalSlices>=maxStashSlices {break}
                visits++
                mi.row.harvest(stash, unsafe.Pointer(unsafe.SliceData(row)), len(row), cap(row), depth+1)
            }
        }
        if keepMap {clearMap(m)}
        return
    '''+s[b:])
        subprocess.run(['gofmt','-w',f],check=True)
    build(name)

def config():
    cfg=json.loads((e/'bench/binding.json').read_text())
    cfg['batch']=96
    for nm in dims:cfg['profiles'][nm]={'weights':{'Groups':1}}
    (e/'bench/curve.json').write_text(json.dumps(cfg,indent=2)+'\n')

if __name__=="__main__":
    config()
    curve("curve8","release8")
    curve("curveReview","reviewed")
    curve("curvePrefix","reviewed",True)

