"""Inventory original artifacts and count recorded lines, including interrupted streams."""
from pathlib import Path
from collections import Counter
import csv,gzip,hashlib,json

here=Path(__file__).resolve().parent
base=here/'tero-native'
counts=Counter()
with (here/'records.tsv').open('w') as f:
    out=csv.writer(f,delimiter='\t',lineterminator='\n')
    out.writerow(['path','scope','status','bytes','json_lines','timing_windows','sha256'])
    for file in sorted(base.rglob('*')):
        if not file.is_file() or '__pycache__' in file.parts:continue
        content=file.read_bytes()
        path=file.relative_to(base)
        area=path.parts[0] if len(path.parts)>1 else 'lab'
        partial='.interrupted' in file.name or file.suffix in ('.part','.incomplete')
        status='interrupted' if partial else 'saved'
        lines=timed=''
        if partial or file.name.endswith(('.jsonl','.jsonl.gz')):
            data=gzip.decompress(content) if file.suffix=='.gz' else content
            records=data.splitlines()
            lines=len(records)
            timed=0
            for line in records:
                try: row=json.loads(line)
                except ValueError:
                    if not partial:raise
                    continue
                if row.get('kind')=='time':timed+=1
            if not partial and area=='raw':
                counts['raw JSONL files']+=1
                counts['raw JSONL lines']+=lines
                counts['raw timing windows']+=timed
        out.writerow([path,area,status,len(content),lines,timed,hashlib.sha256(content).hexdigest()])
        counts[area]+=1
        counts['total']+=1
        counts['interrupted']+=partial
print(dict(counts))
