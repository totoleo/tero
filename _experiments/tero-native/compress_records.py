"""Losslessly compress completed runs only. The reader accepts both storage formats."""
from pathlib import Path
import gzip,sys
from summary import read
raw=Path(__file__).resolve().parent/'raw'
def compress(folder):
    if not (folder/'gains.csv').exists():return 0
    plan,data=read(folder)
    n=0
    for profile,cohorts in data.items():
        for seed in cohorts:
            original=folder/f'{profile}-{seed}.jsonl'
            if not original.is_file():continue
            buf=original.read_bytes()
            packed=gzip.compress(buf,compresslevel=7,mtime=0)
            dest=original.with_suffix('.jsonl.gz')
            with dest.open('xb') as out:out.write(packed)
            if gzip.decompress(dest.read_bytes())!=buf:raise ValueError(dest)
            original.unlink()
            n+=1
    if n:
        check,records=read(folder)
        if check!=plan or records!=data:raise ValueError(folder)
    return n
if __name__=='__main__':
    names=[raw/a for a in sys.argv[1:]] if len(sys.argv)>1 else [p.parent for p in sorted(raw.glob("*/plan.json"))]
    print('compressed and verified',sum(compress(f) for f in names),'runs')
