"""Freeze the exact source of each benchmark variant; no external checkout needed to rebuild."""
import difflib
import io,tarfile
from hashlib import sha256
import json, os, shutil, subprocess
from pathlib import Path

d=Path(os.environ["D"])
e=Path(__file__).resolve().parent
r=Path(os.environ.get("R","."))
def files(p):
    return {str(f.relative_to(p)):f.read_bytes() for f in sorted(p.rglob('*')) if f.is_file()}
def digest(data):
    return sha256(b''.join(name.encode()+b'\0'+sha256(value).digest() for name,value in sorted(data.items()))).hexdigest()

if __name__=="__main__":
    root=e/'sources'
    root.mkdir(exist_ok=True)
    base=files(d/'base')
    versions={'base','isolated','clean','native','child','leafguard'}
    for plan in (e/'raw').glob('*/plan.json'):
        versions.update(json.loads(plan.read_text())['versions'].split(','))
    subprocess.run(['git','archive','--format=tar.gz','--output',root/'base.tar.gz','48957f2'],cwd=r,check=True)
    out={}
    diffs={}
    for v in sorted(versions):
        s=files(d/v)
        if set(base)-set(s):raise ValueError("Unexpected deletion "+v)
        patch=[]
        for k in sorted(s):
            if base.get(k)==s[k]: continue
            if not k.endswith(('.go','.json','.s','.md')):raise ValueError((v,k))
            ds=difflib.unified_diff(base.get(k,b'').decode().splitlines(True),s[k].decode().splitlines(True),
                fromfile='a/'+k if k in base else '/dev/null',tofile='b/'+k)
            for line in ds:
                patch.append(line if line.endswith('\n') else line+'\n\\ No newline at end of file\n')
        diffs[v+'.patch']=''.join(patch).encode()
        mode='std'
        if v in ('foldprobe','foldprobeg127','joinedRead','joinedAppend'):mode='fold'
        elif v.startswith('stock'):mode='pair'
        elif v in ('plain','pairread','groupalone','bothgroupread'):mode='group'
        elif v in ('finalprobe','probeg127','proberead') or (d/(v+'-overlay-path')).exists():mode='probe'
        out[v]={'sha256':digest(s),'overlay':mode}
    with tarfile.open(root/'diffs.tar.gz','w:gz',compresslevel=9) as archive:
        for key,val in sorted(diffs.items()):
            member=tarfile.TarInfo(key)
            member.size=len(val)
            archive.addfile(member,io.BytesIO(val))
    with tarfile.open(root/'diffs.tar.gz','r:gz') as archive:
        for key,val in sorted(diffs.items()):
            if archive.extractfile(key).read()!=val:raise ValueError('Archive mismatch '+key)
    (root/'index.json').write_text(json.dumps(out,indent=2)+'\n')
    print('Saved',len(out),'source trees')
