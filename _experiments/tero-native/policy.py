"""Replay real calls with mixed object ownership on a fixed message sequence."""
from create import *
import json
policies=['R0','R25','R50','R75','R100','OnlyNested','OnlyGroups','EscapeNested']
profiles=[p+policy for p in ['Fleet','Plus5','Plus20'] for policy in policies if p!='Fleet' or policy.startswith('R')]
extra='''
// Choose ownership independently from wire generation. The same seed
// gives nested subsets for all fractions, without regenerating inputs.
func setOwnership(trace *simTrace, name string, seed int64) {
    count:=len(trace.frames)
    for _,prefix:=range []string{"Fleet","Plus5","Plus20"}{
        if !strings.HasPrefix(name,prefix){ continue }
        policy:=strings.TrimPrefix(name,prefix)
        if strings.HasPrefix(policy,"R"){
            var share int
            if _,err:=fmt.Sscanf(policy,"R%d",&share);err!=nil || share<0 || share>100{panic("bad reuse quota")}
            r:=rand.New(rand.NewSource(seed^0x335817))
            for _,i:=range r.Perm(count)[:count*share/100]{trace.frames[i].loan=true}
        } else {
            for i:=range trace.frames{
                f:=&trace.frames[i]
                switch policy {
                case "OnlyNested":f.loan=f.service=="Nested"
                case "OnlyGroups":f.loan=f.kind=="GroupedMaps"||f.kind=="TenLists"
                case "EscapeNested":f.loan=f.service!="Nested"
                default: f.loan=true
                }
            }
        }
        return
    }
    for i:=range trace.frames{trace.frames[i].loan=true}
}
'''
def setup():
    cfg=json.loads((e/'bench/binding.json').read_text())
    for p in profiles:
        ref=next(k for k in ('Fleet','Plus5','Plus20') if p.startswith(k))
        cfg["profiles"][p]=cfg["profiles"][ref]
    (e/'bench/policy.json').write_text(json.dumps(cfg,indent=2)+'\n')

def patch(dest,trial=False):
    helper=extra.replace('{"Fleet","Plus5","Plus20"}','{"Trial"}') if trial else extra
    f=dest/'tests/synthetic_data_test.go'
    s=f.read_text()
    s=s.replace('type simFrame struct {','type simFrame struct {\n loan bool')
    assert s.count('return trace, nil')==1
    f.write_text(s.replace('return trace, nil','setOwnership(trace,name,seed)\n return trace,nil')+helper)
    m=dest/'tests/synthetic_mix_test.go'
    s=m.read_text()
    a=s.index('func (w *simWorker) do(')
    z=s.index('\n',a)
    s=s[:z]+'''
        if !f.loan {
            switch op{
            case "Reuse":op="Decode"
            case "ReuseEdit":op="EditWrite"
            }
        }
    '''+s[z:]
    s=s.replace('type simWorker struct {','type simWorker struct {\n ownedCount int')
    s=s.replace('w.keep[i%len(w.keep)] = v','w.keep[w.ownedCount%len(w.keep)]=v\n w.ownedCount++')
    assert 'w.ownedCount++' in s
    m.write_text(s)
    lab=dest/'tests/simlab_linux_test.go'
    s=lab.read_text()
    s=s.replace('type labInfo struct {','type labInfo struct {\n Loan int\n LoanBytes int64\n LoanKinds map[string]int\n LoanHash []string')
    s=s.replace('m := labInfo{','m := labInfo{LoanKinds:map[string]int{},')
    s=s.replace('m.Digests = append(m.Digests, t.digest)','''m.Digests = append(m.Digests, t.digest)
        mask:=make([]byte,len(t.frames))
        for i,f:=range t.frames{
            if f.loan {
                m.Loan++
                m.LoanBytes+=int64(len(f.wire))
                m.LoanKinds[f.kind]++
                mask[i]=1
            }
        }
        m.LoanHash=append(m.LoanHash,fmt.Sprintf("%x",sha256.Sum256(mask)))
    ''')
    assert 'm.LoanHash=append(' in s
    lab.write_text(s.replace('import (','import (\n "crypto/sha256"',1))
    subprocess.run(['gofmt','-w',f,m,lab],check=True)

if __name__=='__main__':
    setup()
    for arg in sys.argv[1:]:
        name,base=arg.split(':')
        dest=d/name
        shutil.copytree(d/base,dest)
        patch(dest)
        build(name)

