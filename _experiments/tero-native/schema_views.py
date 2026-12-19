"""Decode identical synthetic bytes with four different destination schemas."""
from pathlib import Path
import subprocess
from summary import need

views=('solo','scalar','init','rpc')
kinds=('simGroups','simDeep','simShort')

def replace(text,a,b):
    need(text.count(a)==1,(a,text.count(a)))
    return text.replace(a,b)

def install(repo):
    source=repo/'tests/synthetic_data_test.go'
    edits=repo/'tests/synthetic_mix_test.go'
    data=replace(source.read_text(),'type simProfile struct {','type simProfile struct {\n View string `json:"view,omitempty"`')
    edit=edits.read_text()
    defs=''
    convert=''
    more=''
    for name in kinds:
        row=data.split('type '+name+' struct {',1)[1].split('\n}',1)[0]
        need('Rows ' in row and row.count('frugal:')==1,name)
        fields='Sequence int64 `frugal:"2,required,i64"`\n Label string `frugal:"3,default,string"`\n'+row
        convert+='case *'+name+':\n switch mode {\ncase "solo": return nil\n'
        for view in views[1:]:
            typ=name+view.title()
            base='\n Base *ArchRPCBase `frugal:"255,optional,ArchRPCBase"`' if view=='rpc' else ''
            defs+='type '+typ+' struct {\n'+fields+base+'\n}\n'
            if view!='scalar':
                defs+='func (o *'+typ+') InitDefault(){o.Label="unset"}\n'
            extra=', Base:base' if view=='rpc' else ''
            convert+='case "'+view+'":\n f.value=&'+typ+'{Rows:v.Rows,Sequence:seq,Label:label'+extra+'}\n f.newV=func()any{return new('+typ+')}\n'
            more+='case *'+typ+':\n w:=&'+name+'{Rows:v.Rows}\n simEdit(w)\n v.Rows=w.Rows\n'
        convert+='default:return fmt.Errorf("bad view %s",mode)\n}\n'
    edit=replace(edit,'case *simShort:',more+'\n case *simShort:')
    edits.write_text(edit)
    hook='''if p.View!="" {
        for i:=range trace.frames{
            if e:=simWireView(&trace.frames[i],p.View,i);e!=nil{return nil,e}
        }
    }'''
    data=replace(data,'hash := sha256.New()',hook+'\n hash := sha256.New()')
    source.write_text(data+'\n'+defs+replace(extend,'SWITCH_CASES',convert))
    subprocess.run(['gofmt','-w',source,edits],check=True)

extend=r'''
// Valid metadata independent of the reader. Only the view changes. Extra
// has one entry so the bytes are stable across separate map iterations.
func simWireView(f *simFrame,mode string,position int)error{
    switch f.kind{
    case "ShortI32","GroupedMaps","TenLists":
    default:return nil
    }
    seq:=int64(20000000+position)
    label:=fmt.Sprintf("s-%08d",position)
    base:=&ArchRPCBase{LogID:fmt.Sprintf("synth-%016d",seq),Caller:"gw",Addr:"local",Client:"tester",Extra:map[string]string{"mode":"synthetic"}}
    b,e:=freflect.Append(nil,base)
    if e!=nil{return e}
    var header []byte
    header=thrift.Binary.AppendFieldBegin(header,thrift.I64,2)
    header=thrift.Binary.AppendI64(header,seq)
    header=thrift.Binary.AppendFieldBegin(header,thrift.STRING,3)
    header=thrift.Binary.AppendString(header,label)
    if len(f.wire)==0||f.wire[len(f.wire)-1]!=0{return fmt.Errorf("missing stop")}
    // Alternate field order without disturbing the original field sequence.
    // Keep the optional leading test marker at byte zero.
    at:=len(f.wire)-1
    if position%2==0{
        at=0
        if f.wire[0]==8 && len(f.wire)>7 && f.wire[1]==0x75 && f.wire[2]==0x30{at=7}
    }
    dst:=make([]byte,0,len(f.wire)+len(header)+3+len(b))
    dst=append(dst,f.wire[:at]...)
    dst=append(dst,header...)
    dst=append(dst,f.wire[at:len(f.wire)-1]...)
    dst=thrift.Binary.AppendFieldBegin(dst,thrift.STRUCT,255)
    dst=append(dst,b...)
    f.wire=append(dst,0)
    switch v:=f.value.(type){
        SWITCH_CASES
        default:return fmt.Errorf("unexpected root %T",v)
    }
    f.size+=len(header)
    if mode=="rpc"{f.size+=3+len(b)}
    return nil
}
'''
