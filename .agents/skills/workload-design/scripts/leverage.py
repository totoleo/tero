"""Translate sampled baseline time shares into conditional speedup ceilings."""
import argparse
import csv
import math

ap = argparse.ArgumentParser(description=__doc__)
ap.add_argument("csv_file", help="columns family,time_pct from one baseline")
ap.add_argument("--where", action="append", default=[], metavar="KEY=VALUE")
ap.add_argument("--gain", type=float, default=10)
ap.add_argument("--marginal", action="store_true", help="model each separately summarized share in isolation")
args = ap.parse_args()
if not math.isfinite(args.gain) or args.gain <= 1:
    ap.error("gain must be finite and >1")
where = dict(x.split("=", 1) for x in args.where)
with open(args.csv_file, newline="") as f:
    rows = [r for r in csv.DictReader(f) if all(r[k] == v for k,v in where.items())]
for key in ("profile","op","version","seeds"):
    if len({r.get(key) for r in rows}) > 1:
        ap.error("select a single "+key)
shares = {r["family"]: float(r["time_pct"])/100 for r in rows}
if (not rows or len(shares) != len(rows) or any(not 0<=p<=1 for p in shares.values())
        or (not args.marginal and not math.isclose(sum(shares.values()), 1, abs_tol=0.0001))):
    ap.error("need unique disjoint families summing to 100%")
print("family\ttime_pct\tmodeled_x\tceiling_x")
for name,p in shares.items():
    gain = 1/(1-p+p/args.gain)
    ceiling = 1/(1-p) if p < 1 else math.inf
    print(f"{name}\t{100*p:.4f}\t{gain:.4f}\t{ceiling:.4f}")
