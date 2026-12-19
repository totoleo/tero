"""Generate plain Go sizing and encoding loops for eligible resolved schemas in a temporary test package."""
from pathlib import Path
from hashlib import sha256
import argparse,json,os,re,shutil,subprocess
from summary import need,read
from rightsize import sub
import holdout
from run import COST
lab=Path(__file__).resolve().parent
versions=['revised','staticRange','staticPairs','staticSize']
profiles=['Long','Short','SpreadLong','Groups','Ten','OneI32','GroupsWide','OneI32Varied','Fleet','Plan10','Plus20Drift']
seeds=[67079,69653,71209,73961]
width={2:1,3:1,4:8,6:2,8:4,10:8}

def ident(name):
    need(re.fullmatch('[a-zA-Z_][a-zA-Z_0-9]*',name),name)
    return name

class Emitter:
    def __init__(self,measure,predict):
        self.measure,self.predict=measure,predict
        self.lines=[]
        self.serial=0
    def add(self,line):
        self.lines.append(line)
    def fresh(self):
        self.serial+=1
        return 'v'+str(self.serial)
    def fixed(self,t):
        return width.get(t['Tag'],0)
    def text(self,expr):
        if self.measure:self.add('n+=4+len('+expr+')')
        else:self.add('b=binary.BigEndian.AppendUint32(b,uint32(len('+expr+'))); b=append(b,'+expr+'...)')
    def group(self,expr,level):
        # All matching keys must be present in this map. The predictor is
        # stack local and never carries contents across API calls.
        if self.measure:
            self.add('n+=6+8*len('+expr+')')
        else:self.add('b=append(b,11,11); b=binary.BigEndian.AppendUint32(b,uint32(len('+expr+')))')
        self.add('{found:=false')
        if self.predict and level>0:
            self.add('if len('+expr+')==2 { if keys,left,right:=pair.lookup('+expr+'); keys!=nil {')
            if self.measure:self.add('n+=len(keys.first)+len(left)+len(keys.second)+len(right)')
            else:
                for term in ('keys.first','left','keys.second','right'):self.text(term)
            self.add('found=true } }')
        self.add('if !found{left:=len('+expr+'); for k,v:=range '+expr+' {')
        if self.measure:self.add('n+=len(k)+len(v)')
        else:self.text('k');self.text('v')
        self.add('left--; if left==0{break} } } }')

    def emit(self,t,x,depth=0,present=False):
        tag=t['Tag']
        need(tag in (*width,11,12,13,15),tag)
        if t.get('Pointer'):
            item=dict(t,Pointer=False)
            if not present:
                need(tag==12,('nonstruct pointer outside guarded field',x))
                self.add('if '+x+'==nil { '+('n++' if self.measure else 'b=append(b,0)')+' } else {')
            self.emit(item,'(*'+x+')',depth)
            if not present:self.add('}')
        elif tag in width:
            if self.measure:self.add('n+='+str(width[tag]))
            elif tag==2:self.add('if '+x+'{b=append(b,1)}else{b=append(b,0)}')
            elif tag==3:self.add('b=append(b,byte('+x+'))')
            elif tag==4:self.add('b=binary.BigEndian.AppendUint64(b,math.Float64bits(float64('+x+')))')
            else:
                bits=str(8*width[tag])
                self.add('b=binary.BigEndian.AppendUint'+bits+'(b,uint'+bits+'('+x+'))')
        elif tag==11:self.text(x)
        elif tag==12:
            fixed=1
            for f in t.get('Fields',[]):
                body=f['Type']
                term=x+'.'+ident(f['Name'])
                header=body['Tag']
                fid=int(f['Id'])
                need(0<=fid<65536,(fid,x))
                omit=f['OmitNil'] or f['OmitZero']
                if self.measure and not omit:
                    fixed+=3
                    if self.fixed(body):
                        fixed+=self.fixed(body)
                        continue
                if omit:
                    zero='nil' if f['OmitNil'] else {11:'""',2:'false'}.get(header,'0')
                    self.add('if '+term+'!='+zero+' {')
                    if self.measure:self.add('n+=3')
                if not self.measure:self.add(f'b=append(b,{header},{fid>>8},{fid&255})')
                self.emit(body,term,depth,f['OmitNil'])
                if omit:self.add('}')
            self.add('n+='+str(fixed) if self.measure else 'b=append(b,0)')
        elif tag==15:
            elem=t['Value']
            if self.measure:
                if self.fixed(elem):
                    self.add(f'n+=5+{self.fixed(elem)}*len({x})');return
                self.add('n+=5')
            else:self.add(f'b=append(b,{elem["Tag"]});b=binary.BigEndian.AppendUint32(b,uint32(len({x})))')
            v=self.fresh()
            self.add('for _,'+v+':=range '+x+' { _='+v)
            self.emit(elem,v,depth+1)
            self.add('}')
        elif tag==13:
            a,b=t['Key'],t['Value']
            if a['Tag']==b['Tag']==11 and not a.get('Pointer') and not b.get('Pointer'):
                self.group(x,depth)
                return
            if self.measure:
                unit=self.fixed(a)+self.fixed(b)
                self.add(f'n+=6+{unit}*len({x})')
                if self.fixed(a) and self.fixed(b):return
            else:
                self.add(f'b=append(b,{a["Tag"]},{b["Tag"]});b=binary.BigEndian.AppendUint32(b,uint32(len({x})))')
            k,v=self.fresh(),self.fresh()
            self.add(f'for {k},{v}:=range {x} {{ _={k};_={v}')
            for term,z in ((a,k),(b,v)):
                if not self.measure or not self.fixed(term):self.emit(term,z,depth)
            self.add('}')

def generate(layout,source,variant):
    predict=variant!='staticRange'
    writer=variant!='staticSize'
    definitions={}
    for k,meta in sorted(layout.items()):
        if not meta:continue
        name=ident(meta['Name'])
        need(definitions.setdefault(name,meta)==meta,k)
    need({'ArchListOfPtrStructs','simGroups','simShort','simDeep'}<=set(definitions),list(definitions))
    out=['''// Generated for the synthetic experiment. No change to user types.
package tests
import ("encoding/binary";"math";"github.com/cloudwego/frugal/internal/jit/codec")
var _=binary.BigEndian
var _=math.Float64bits
func init(){
    codec.TrialEncodedSize=staticObjectSize
''']
    if writer:out.append('codec.TrialAppend=staticObjectAppend')
    out.append('}')
    if predict:
        out.append(source[source.index('type shortMapKeys struct'):source.index('func writeStringEntry(')])
    for measure in ([True,False] if writer else [True]):
        label='Size' if measure else 'Append'
        arg='' if measure else 'b []byte,'
        ret='int' if measure else '[]byte'
        params='' if measure else 'b,'
        out.append('func staticObject'+label+'('+arg+'val interface{})('+ret+',bool){switch x:=val.(type){')
        for name in sorted(definitions):
            out.append(f'case *{name}:return static{label}{name}({params}x),true')
        out.append('default:return '+('0' if measure else 'b')+',false}}')
        for name,t in sorted(definitions.items()):
            start='0' if measure else 'b'
            out.append(f'func static{label}{name}({arg}x *{name}){ret}{{ if x==nil{{return {start}}}')
            if predict:out.append('var pair stringMapPair;_ = &pair')
            if measure:out.append('n:=0')
            code=Emitter(measure,predict)
            code.emit(t,'x')
            out.extend(code.lines)
            out.append('return '+('n' if measure else 'b')+'}')
    return '\n'.join(out)+'\n'

def hooks(src):
    s=sub(src,'func EncodedSize(val interface{}) int {','''// Registered only by generated code in the synthetic test package.
var TrialEncodedSize func(interface{})(int,bool)
var TrialAppend func([]byte,interface{})([]byte,bool)
func EncodedSize(val interface{}) int {
    if TrialEncodedSize!=nil{if n,ok:=TrialEncodedSize(val);ok{return n}}''')
    marker='func EncodeObject(buf []byte, w thrift.NocopyWriter, val interface{}) (int, error) {'
    s=sub(s,marker,marker+'''
    // Limit append to the caller's supplied length. Short buffers re-enter
    // the original error path. A writer always uses the normal decoder's peer.
    if TrialAppend!=nil && w==nil && len(buf)>0{
        if out,ok:=TrialAppend(buf[:0:len(buf)],val);ok && len(out)<=len(buf){return len(out),nil}
    }''')
    marker='func AppendObject(dst []byte, val interface{}) ([]byte, error) {'
    return sub(s,marker,marker+'''
    if TrialAppend!=nil{if out,ok:=TrialAppend(dst,val);ok{return out,nil}}''')


def config():
    c=holdout.config()
    fixed=json.loads((lab/'bench/binding.json').read_text())['profiles']
    for k in ('Long','SpreadLong','Short'):c['profiles'][k]=fixed[k]
    for name in ('Plan10','Plus20Drift'):COST[name]=COST['Plus20']
    return c

def schema(d):
    root=d/'schema-probe'
    shutil.copytree(d/'revised',root)
    tests=root/'tests'
    shutil.copyfile(lab/'extra/static_schema_test.go',tests/'static_schema_test.go')
    cmd=['go','test','-count=1','-mod=readonly','-v','-run','^TestExportSchema$',
         'archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','static_schema_test.go']
    log=d/'export.log'
    env=dict(os.environ,TERO_SCHEMA=str(d/'schema.json'))
    with log.open('x') as out:ret=subprocess.run(cmd,cwd=tests,env=env,stdout=out,stderr=subprocess.STDOUT)
    if ret.returncode:print(log.read_text()[-1300:],flush=True)
    ret.check_returncode()
    return json.loads((d/'schema.json').read_text())

def prepare(d,stored=None,append=False):
    from snapshot import files,digest
    from harness import inputs
    from append_lab import patch as writer
    source=holdout.restore(d,lab/'row-guard.patch')
    layout=schema(d) if stored is None else json.loads(stored.read_text())
    loc='internal/jit/codec/enc_runtime.go'
    generated='tests/synthetic_static_test.go'
    if append:writer(d/'revised')
    original=(d/'revised'/loc).read_text()
    proof={}
    for name in versions:
        root=d/name
        if name!='revised':
            shutil.copytree(d/'revised',root)
            (root/loc).write_text(hooks(original))
            (root/generated).write_text(generate(layout,original,name))
            subprocess.run(['gofmt','-w',root/loc,root/generated],check=True)
        tree=files(root)
        lib={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
        control=dict(lib)
        control[loc]=original.encode()
        need(digest(control)==source['revised']['library'],name)
        model=tree.pop(generated,b'')
        proof[name]=dict(complete=digest(files(root)),library=digest(lib),harness=digest(inputs(tree)),
                        generated=sha256(model).hexdigest(),generated_bytes=len(model))
    need(len({v['harness'] for v in proof.values()})==1,'measurement programs')
    need(len({v['library'] for v in proof.values()})==2,'only dispatch differs')
    need(len({v['generated'] for v in proof.values()})==4,'distinct static programs')
    return proof

def unit(log,variant,count):
    lines=log.read_text().splitlines()
    need('PASS' in lines and all(any(line.startswith('--- PASS: Test'+name+' ') for line in lines)
         for name in ('APIContract_Backend','StaticWrites','ApacheContainerInterop')),log)
    matches=[re.fullmatch(r'STATIC values=(\d+) short=(\d+) families=(\d+) writer=(true|false)',line) for line in lines if line.startswith('STATIC ')]
    need(len(matches)==1 and matches[0],log)
    m=matches[0]
    need(int(m[3])==count and int(m[1])==49*count+14 and int(m[2])>0 and
         (m[4]=='true')==(variant!='staticSize'),(log,count,m.groups()))
    return int(m[1]),int(m[2])

def inspect(d,folder,plan):
    for k in ['schema.json','export.log']:
        if k=='schema.json' and (folder/k).exists():need((d/k).read_bytes()==(folder/k).read_bytes(),k)
        shutil.copyfile(d/k,folder/k)
    layout=json.loads((d/'schema.json').read_text())
    count=sum(bool(t) for t in layout.values())
    print('matched labels',count,'of',len(layout),'templates',len({v['Name'] for v in layout.values() if v}),flush=True)
    for name in versions[1:]:
        log=folder/(name+'-wires.log')
        if not log.exists():
            probe=d/('check-'+name)
            shutil.copytree(d/name,probe)
            tests=probe/'tests'
            shutil.copyfile(lab/'extra/static_checks_test.go',tests/'static_checks_test.go')
            cmd=['go','test','-gcflags=all=-d=checkptr=2','-count=1','-mod=readonly','-v',
                 '-run','^Test(APIContract.*|ApacheContainerInterop|StaticWrites)$',
                 'archetypes_test.go','api_contract_test.go','apache_containers_test.go',
                 'synthetic_data_test.go','synthetic_mix_test.go','synthetic_static_test.go','static_checks_test.go']
            with (probe/'check.log').open('x') as out:
                rc=subprocess.run(cmd,cwd=tests,stdout=out,stderr=subprocess.STDOUT)
            if rc.returncode:print((probe/'check.log').read_text()[-1800:],flush=True)
            rc.check_returncode()
            unit(probe/'check.log',name,count)
            shutil.copyfile(probe/'check.log',log)
        print('PASS',name,unit(log,name,count),flush=True)

def verify(folder):
    p,d=read(folder)
    need(p['versions'].split(',')==versions and p['config']==config() and p['ops']==['Encode','EditWrite','ReuseEdit'],folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and p['rounds']==6 and p['scale']==4 and
             p['seeds']==','.join(map(str,seeds)),folder)
    layout=json.loads((folder/'schema.json').read_text())
    count=sum(bool(t) for t in layout.values())
    need(count<len(layout) and count>=6,folder)
    need('--- PASS: TestExportSchema ' in (folder/'export.log').read_text(),folder)
    comparisons=[unit(folder/(name+'-wires.log'),name,count) for name in versions[1:]]
    need(all(v==comparisons[0] for v in comparisons),folder)
    results={}
    for prof,parts in d.items():
        counts=[sum(v[0] for kind,v in m['info']['ByType'].items() if layout[kind]) for m,_,_ in parts.values()]
        need(len(set(counts))==1,prof)
        results[prof]=counts[0]
    return results

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    p.add_argument('--append',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=profiles,seeds=seeds,
          config=config,prepare=lambda d:prepare(d,append=a.append),inspect=inspect,smoke_count=1,
          scale=4,ops=['Encode','EditWrite','ReuseEdit'])
    print('PASS direct writer coverage',verify(a.out))

