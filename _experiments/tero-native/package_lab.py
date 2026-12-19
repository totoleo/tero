"""Prepare and verify an archive outside the lab directory."""
from pathlib import Path
from hashlib import sha256
import argparse,zipfile

root=Path(__file__).resolve().parent

def select():
    for f in sorted(root.rglob('*')):
        if '.git' in f.parts or '__pycache__' in f.parts or f.suffix=='.pyc' or f.name=='SHA256SUMS':continue
        if not f.is_file():continue
        if f.is_symlink() or f.suffix in ('.tmp','.part','.test'):raise ValueError(f)
        yield f

def package(dest):
    if root in dest.parents or dest.exists():raise ValueError('choose a new file outside the lab')
    sums=root/'SHA256SUMS'
    paths=list(select())
    sums.write_text(''.join(f'{sha256(f.read_bytes()).hexdigest()}  {f.relative_to(root)}\n' for f in paths))
    paths.append(sums)
    with zipfile.ZipFile(dest,'x',compression=zipfile.ZIP_DEFLATED,compresslevel=9) as archive:
        for f in paths:
            meta=zipfile.ZipInfo('tero-native/'+str(f.relative_to(root)),date_time=(2026,12,18,0,0,0))
            mode=0o100755 if f.suffix=='.sh' else 0o100644
            meta.external_attr=mode<<16
            archive.writestr(meta,f.read_bytes(),compress_type=zipfile.ZIP_DEFLATED,compresslevel=9)
    with zipfile.ZipFile(dest) as archive:
        if archive.testzip() is not None or len(archive.namelist())!=len(paths):raise ValueError('archive')
        for f in paths:
            if archive.read('tero-native/'+str(f.relative_to(root)))!=f.read_bytes():raise ValueError(f)
    print('Archive',len(paths),'files',dest.stat().st_size,'bytes',sha256(dest.read_bytes()).hexdigest())

if __name__=='__main__':
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('dest',type=Path)
    package(ap.parse_args().dest.resolve())
