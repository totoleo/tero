"""Retry incomplete batches with the original seed and permutation index."""
from pathlib import Path
from types import SimpleNamespace
import os,sys,json
import run
out=Path(sys.argv[1]).resolve()
args=SimpleNamespace(**json.loads((out/'plan.json').read_text()))
args.root=Path(args.root)
cfg=json.loads(Path(os.environ["TERO_MIX_CONFIG"]).read_text())
assert cfg==args.config
seeds=list(map(int,args.seeds.split(',')))
profiles=args.profiles.split(',')
for si,seed in enumerate(seeds):
    shift=si%len(profiles)
    order=profiles[shift:]+profiles[:shift]
    if si%2:order.reverse()
    for name in order:
        dst=out/f'{name}-{seed}.jsonl'
        if dst.is_file() or Path(str(dst)+".gz").is_file():continue
        part=dst.with_suffix('.part')
        if part.exists():part.rename(dst.with_suffix('.interrupted'))
        print('retry',seed,name,flush=True)
        with part.open('x') as f:
            run.execute(args,name,seed,si,args.versions.split(','),f)
        part.rename(dst)
