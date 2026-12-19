"""Compare materialized single-element rows as an ownership unit, independently of dispatch."""
from create import *
from pathlib import Path

def sub(s,a,b):
    if s.count(a)!=1: raise ValueError((a,s.count(a)))
    return s.replace(a,b)

def patch(repo, attached, direct):
    root=repo/'internal/jit/codec'
    dec=root/'dec_runtime.go'
    code=dec.read_text()
    files=[dec]
    if attached:
        stash=root/'dec_reuse.go'
        f=stash.read_text()
        f=sub(f,'type reuseStash struct {','type reuseStash struct {\n attached []*map[string]string')
        f=sub(f,'func (s *reuseStash) wipe() {','''func (s *reuseStash) wipe() {
            if len(s.attached)>0 {clearSlice(s.attached);s.attached=s.attached[:0]}''')
        f=sub(f,'s.ranges = nil','s.attached=nil\n s.ranges = nil')
        stash.write_text(f)
        row=root/'dec_reuse_rows.go'
        r=row.read_text()
        r=sub(r,'if !s.renewStorage(data) {','''if !s.renewStorage(data) {
            if n==1 && r.table!=nil && depth+1<maxHarvestDepth && s.keepRowTable((*map[string]string)(data)){return}''')
        row.write_text(r+'\n'+(e/'cases/attached_row.go.txt').read_text())
        files+=[stash,row]
        sig='func tryStringMapPair(src []byte, s *noscanSlab, stash *reuseStash, key uintptr) (map[string]string, int) {'
        code=sub(code,sig,sig+'''
            return tryStringMapInto(src,s,stash,key,nil)
        }

        func tryStringMapInto(src []byte, s *noscanSlab, stash *reuseStash, key uintptr, m map[string]string) (map[string]string,int){''')
        code=sub(code,'m := reuseOrMakeMap[string, string](stash, key, 2)','if m==nil{m=reuseOrMakeMap[string,string](stash,key,2)}')
        idx=code.index('if base, capacity := stash.popSlice(md.rtKey, count);')
        code=code[:idx]+'''if count==1 && len(stash.attached)>0 && md.fast==mapFastStrStr && md.rtKey==rowTableType {
                return decodeRowTable(md,buf,pos,dst,slab,cur,depth,stash)
            }
            '''+code[idx:]
    if direct:
        idx=code.index('pos, err = decodeMapList(md.vMapDesc, buf, pos+5, count,')
        one='''if count==1 && md.vMapDesc.fast==mapFastStrStr {
            inner:=md.vMapDesc
            START
                if one,n:=tryStringMapPair(buf[pos+5:],slab,stash,inner.rtKey);n!=0{
                    if stash!=nil{
                        if base,c:=stash.popSlice(inner.rtKey,1);base!=nil{
                            row=unsafe.Slice((*unsafe.Pointer)(base),c)[:1]
                        }
                    }
                    if row==nil{row=make([]unsafe.Pointer,1)}
                    row[0]=*(*unsafe.Pointer)(unsafe.Pointer(&one))
                    pos+=5+n
                    break
                }
            END
        }
        '''
        if attached:
            one=one.replace("START",'''if stash!=nil && len(stash.attached)>0 && inner.rtKey==rowTableType {
                slot:=stash.attached[len(stash.attached)-1]
                if _,n:=tryStringMapInto(buf[pos+5:],slab,stash,inner.rtKey,*slot);n!=0{
                    stash.popRowTable()
                    row=unsafe.Slice((*unsafe.Pointer)(unsafe.Pointer(slot)),1)
                    pos+=5+n
                    break
                }
            }else{''').replace('END','}')
        else:one=one.replace('START','').replace('END','')
        code=code[:idx]+one+code[idx:]
    dec.write_text(code)
    subprocess.run(['gofmt','-w',*files],check=True)

def variant(alias,attached,direct):
    target=d/alias
    if not target.exists():
        shutil.copytree(d/'accepted',target)
        patch(target,attached,direct)
    dest=e/'raw/attached-unit'
    dest.mkdir(exist_ok=True)
    with (dest/(alias+'.log')).open('w') as f:
        subprocess.run(['go','test','-count=3','-mod=readonly','-gcflags=all=-d=checkptr=2',
                        '-run','^Test(Reus|ShortStrings|MapList)','-v','./internal/jit/codec'],
                       cwd=target,stdout=f,stderr=subprocess.STDOUT,check=True)
    build(alias)

if __name__=='__main__':
    for v,a,b in [('linkedRows',True,False),('directRows',False,True),('pairedRows',True,True)]:variant(v,a,b)
