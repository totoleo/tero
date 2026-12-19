"""Verify the temporary row implementation on full, sparse, truncated and mutated frames."""
import rowdiff
from create import *
rowdiff.results=e/'raw/typed-diff'
rowdiff.results.mkdir(exist_ok=True)
base=rowdiff.collect("release8",True)
for name in sys.argv[1:]:
    other=rowdiff.collect(name,True)
    if not rowdiff.compare(base,name,other):raise SystemExit("Different results for "+name)
