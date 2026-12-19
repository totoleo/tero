"""Add optional large unknown fields to the isolated synthetic harness."""
from pathlib import Path
import subprocess
from summary import need

MODES=('none','pad','tail','front')

def amounts(counts,mode,workers=1):
    """Counts are per worker. Each kind starts at index one after shuffling."""
    need(mode in MODES and workers>=1,mode)
    if mode=='none':return (0,0,0)
    rows=[counts.get(k,0) for k in ('ShortI32','GroupedMaps','TenLists')]
    padded=sum(n//2 for n in rows)*workers
    marked=sum(rows)*workers if mode!='pad' else 0
    return padded,marked,16391*padded+7*marked

def install(repo):
    def replace(text,find,put):
        need(text.count(find)==1,find)
        return text.replace(find,put)
    data=repo/'tests/synthetic_data_test.go'
    lab=repo/'tests/simlab_linux_test.go'
    text=replace(data.read_text(),'type simProfile struct {',
        'type simProfile struct {\n Unknown string `json:"unknown,omitempty"`')
    text=replace(text,'type simFrame struct {','type simFrame struct {\n extraBytes int')
    text=replace(text,'hash := sha256.New()',body+'\n hash := sha256.New()')
    data.write_text(text)
    text=replace(lab.read_text(),'type labInfo struct {',
                 'type labInfo struct {\n PaddedFrames,MarkedFrames int\n ExtraBytes int64')
    text=replace(text,'m.Count++','''m.Count++
    switch f.extraBytes {
    case 16398: m.PaddedFrames++;m.MarkedFrames++
    case 16391: m.PaddedFrames++
    case 7: m.MarkedFrames++
    case 0:
    default: panic("unexpected injected length")
    }
    m.ExtraBytes+=int64(f.extraBytes)''')
    lab.write_text(text)
    subprocess.run(['gofmt','-w',data,lab],check=True)

body=r'''
// Inject after shuffling and after the independent schema-evolution pass.
// Keep the original size for all later encodes. The unread fields have
// no counterparts in the Go result.
switch p.Unknown {
case "", "none":
case "pad","tail","front":
    byKind:=map[string]int{}
    prefix:=[]byte{8,0x75,0x30,0,0,0,9}
    for i:=range trace.frames {
        frame:=&trace.frames[i]
        switch frame.kind{
        case "ShortI32","GroupedMaps","TenLists":
        default:continue
        }
        byKind[frame.kind]++
        pad:=byKind[frame.kind]%2==0
        size:=0
        if pad{size+=16391}
        if p.Unknown!="pad"{size+=7}
        if size==0{continue}
        original:=frame.wire
        if len(original)==0||original[len(original)-1]!=0{return nil,fmt.Errorf("invalid STOP")}
        out:=make([]byte,0,len(original)+size)
        if p.Unknown=="front"{out=append(out,prefix...)}
        out=append(out,original[:len(original)-1]...)
        if pad{
            out=append(out,11,127,249,0,0,64,0)
            out=append(out,make([]byte,16384)...)
        }
        if p.Unknown=="tail"{out=append(out,prefix...)}
        out=append(out,0)
        if len(out)-len(original)!=size{return nil,fmt.Errorf("field count")}
        frame.extraBytes=size
        frame.wire=out
    }
default:return nil,fmt.Errorf("invalid unknown-field mode %q",p.Unknown)
}
'''
