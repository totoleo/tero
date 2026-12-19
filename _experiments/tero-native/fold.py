"""Compare direct traversal of i32 to list<map<string,string>> with the generic list-of-map loop."""
from pathlib import Path
import json,os,subprocess,sys,tempfile
lab=Path(__file__).resolve().parent
sys.path.insert(0,str(lab/'opt-in'))
from overlay import overlay,checked,ENC_SHA
def specialize(code,probe):
    body=(lab/'cases/group_fold.go.txt').read_text()
    body=body.replace('PROBEMEASURE','if size,ok:=measureSmallStrings(m);ok{n+=size;continue}' if probe else '')
    body=body.replace('PROBEWRITE','if n,err,ok:=writeSmallStrings(buf[pos:],m);ok{if err!=nil{return start,err};pos+=n;continue}' if probe else '')
    for name in ('measureMapWithPair','encodeMapWithPair'):
        a=code.index('func '+name+'(')
        i=code.index('\n',a)
        line='return groupMeasure(table,pair),nil' if name.startswith('measure') else 'return groupWrite(buf,table,pair)'
        code=code[:i]+'''
    if md.fast==mapFastI32ListRef && md.vMapDesc!=nil && md.vMapDesc.fast==mapFastStrStr {
        table:=*(*map[int32][]map[string]string)(unsafe.Pointer(&rawMap))
        '''+line+'''
    }'''+code[i:]
    return code+'\n'+body
def view(repo,dest,tests=False):
    result=overlay(repo,dest,tests)
    paths=json.loads(result.read_text())["Replace"]
    redirect=Path(paths[str((repo/'internal/jit/codec/enc_runtime.go').resolve())])
    redirect.write_text(specialize(redirect.read_text(),True))
    subprocess.run(['gofmt','-w',redirect],check=True)
    return result
def build_one(name,probe):
    from create import build,d,shutil
    target=d/name
    shutil.copytree(d/'native',target)
    f=target/'internal/jit/codec/enc_runtime.go'
    checked(f,ENC_SHA)
    if probe:
        overlayfile=view(target,Path(tempfile.mkdtemp(dir=d))/'redirect')
        (d/(name+'-overlay-path')).write_text(str(overlayfile))
        os.environ['GOFLAGS']='-overlay='+str(overlayfile)
    else:
        f.write_text(specialize(f.read_text(),False))
        subprocess.run(['gofmt','-w',f],check=True)
    try:build(name)
    finally:os.environ.pop('GOFLAGS',None)
if __name__=='__main__':
    build_one('foldgo',False)
    build_one('foldprobe',True)

