"""Check capacity accounting per Overall row. No throughput is inferred."""
import csv
import sys
from pathlib import Path
from collections import defaultdict

if not sys.argv[1:]:
    sys.exit("usage: capacity.py summary.csv [...]")
out = csv.writer(sys.stdout)
out.writerow("study profile op version count retries failed_B_msg spare_B_msg requested_B_msg".split())
for path in map(Path,sys.argv[1:]):
    fields = "count encoded retries failed_capacity spare".split()
    totals = defaultdict(lambda: [0]*5)
    overall = {}
    with path.open(newline="") as f:
        for r in csv.DictReader(f):
            key = r["profile"],r["op"],r["version"]
            data = [int(r[k]) for k in fields]
            n,size,retry,failed,spare = data
            if n<=0 or min(data)<0 or not abs((size+failed+spare)/n-float(r["requested_per_msg"]))<=1e-5:
                sys.exit(f"account mismatch: {path} {key}")
            if r["kind"]=="Overall":
                if key in overall:
                    sys.exit(f"duplicate: {key}")
                overall[key] = data
            else:
                totals[key] = [x+y for x,y in zip(totals[key],data)]
    if not overall or (totals and totals!=overall):
        sys.exit(f"missing or inconsistent totals: {path}")
    for key,(n,size,retry,failed,spare) in overall.items():
        out.writerow([path.parent.name,*key,n,retry,*[round(x/n,4) for x in (failed,spare,size+failed+spare)]])
