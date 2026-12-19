"""Compare two Linux ELF64 test binaries built in different temporary roots."""
import argparse,hashlib,json,struct,sys
from pathlib import Path
from summary import need,read

names={'.text','.rodata','.data','.noptrdata','.gopclntab'}
def sections(file):
    with file.open('rb') as f:
        hdr=struct.unpack('<16sHHIQQQIHHHHHH',f.read(64))
        need(hdr[0].startswith(b'\x7fELF\x02\x01') and hdr[11]==64,file)
        f.seek(hdr[6])
        rows=[struct.unpack('<IIQQQQIIQQ',f.read(64)) for _ in range(hdr[12])]
        def contents(i):
            x=rows[i]
            f.seek(x[4])
            value=f.read(x[5])
            need(len(value)==x[5],file)
            return value
        strings=contents(hdr[13])
        def name(i):
            return strings[rows[i][0]:].split(b'\0')[0].decode()
        return {name(i):contents(i) for i in range(len(rows)) if name(i) in names}

def compare(old,new,versions):
    def digest(data):return hashlib.sha256(data).hexdigest()
    saved={}
    for v in versions:
        program=v+'.test'
        a,b=(sections(root/'bin'/program) for root in (old,new))
        def norm(value,root):
            return value.replace(bytes(root),b'$BUILD_ROOT')
        need(a.keys()==b.keys()==names,program)
        for k in names:
            if k=='.gopclntab':
                need(norm(a[k],old)==norm(b[k],new),(program,k))
            else:
                need(a[k]==b[k],(program,k))
        saved[program]={k:dict(old=digest(a[k]),new=digest(b[k]),normalized=digest(norm(a[k],old))) for k in a}
    return saved

def verify(folder,report):
    p,records=read(folder)
    data=json.loads(report.read_text())
    need(set(data)=={v+'.test' for v in p['versions'].split(',')},report)
    for program,values in data.items():
        need(set(values)==names,program)
        for k,hashes in values.items():
            need(set(hashes)=={'old','new','normalized'} and all(len(x)==64 for x in hashes.values()),k)
            if k!='.gopclntab':need(hashes['old']==hashes['new']==hashes['normalized'],(k,program))
    for partial in folder.glob('*.interrupted*'):
        if not partial.stat().st_size:continue
        info=json.loads(partial.read_text().splitlines()[0])
        need(info==records[info['profile']][info['seed']][0],partial)
    return len(data)

if __name__=='__main__':
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('folder',type=Path)
    ap.add_argument('old',type=Path)
    ap.add_argument('new',type=Path)
    ap.add_argument('log',type=Path)
    opt=ap.parse_args()
    plan=json.loads((opt.folder/'plan.json').read_text())
    runs=compare(opt.old.resolve(),opt.new.resolve(),plan['versions'].split(','))
    with opt.log.open('x') as f:
        f.write(json.dumps(runs,indent=2)+'\n')
    print('Matched four exact binary sections and normalized Go PC tables for',*runs)

