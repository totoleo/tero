"""Optional controlled list order for arbitrary service ratios and observation of reuse transitions."""
from pathlib import Path
import re,subprocess
from summary import need

lab=Path(__file__).resolve().parent

def install(repo):
    def one(text,old,new):
        need(text.count(old)==1,old)
        return text.replace(old,new)
    root=repo/'tests'
    helper=root/'synthetic_list_series_test.go'
    helper.write_bytes((lab/'cases/list_series_test.go.txt').read_bytes())
    src=root/'synthetic_data_test.go'
    info=root/'simlab_linux_test.go'
    text=one(src.read_text(),'type simProfile struct {','type simProfile struct {\n ListRun int `json:"list_run"`')
    src.write_text(one(text,'hash := sha256.New()','simSeries(trace.frames,p.ListRun)\n hash := sha256.New()'))
    text=one(info.read_text(),'type labInfo struct {','type labInfo struct {\n ListSeries []seriesInfo')
    line='m.Digests = append(m.Digests, t.digest)'
    info.write_text(one(text,line,line+'\n m.ListSeries=append(m.ListSeries,simSeriesInfo(t))'))
    subprocess.run(['gofmt','-w',helper,src,info],check=True)

def switches(short,long,run):
    if run==0:return None
    return 2*min(short,(long+run-1)//run)

def verify(p,data):
    records=[]
    original={}
    for profile,batches in data.items():
        run=p['config']['profiles'][profile].get('list_run')
        if run is None:continue
        need(type(run)==int and 0<=run<=20000,'run length')
        for seed,(m,_,_) in batches.items():
            info=m['info']
            expected=[info['ByType'].get(k,[0])[0] for k in ('ListOfPtrStructs_8','ListOfPtrStructs_64')]
            loans=[info['LoanKinds'].get(k,0) for k in ('ListOfPtrStructs_8','ListOfPtrStructs_64')]
            totals=[0,0]
            need(len(info['ListSeries'])==p['workers'],profile)
            for i,r in enumerate(info['ListSeries']):
                a,b=r['All'],r['Reused']
                hashes=tuple(r[k] for k in ['ShortHash','LongHash','PositionsHash'])
                need(all(re.fullmatch('[a-f0-9]{64}',s) for s in hashes),profile)
                need((a,hashes)==original.setdefault((seed,i),(a,hashes)),profile)
                for j,key in enumerate(['Short','Long']):
                    need(0<=b[key]<=a[key] and a[key]*p['workers']==expected[j],profile)
                    totals[j]+=b[key]
                for z in a,b:
                    need(0<=z['Changes']<=2*min(z['Short'],z['Long']) and z['Changes']%2==0,z)
                    need(bool(z['Changes'])==bool(z['Short'] and z['Long']),z)
                need(b['Changes']<=a['Changes'],profile)
                if run:need(a['Changes']==switches(a['Short'],a['Long'],run),profile)
                if a['Short']+a['Long']==b['Short']+b['Long']:need(a==b,profile)
                records.append(dict(profile=profile,seed=seed,worker=i,run=run,
                    short=a['Short'],long=a['Long'],switches=a['Changes'],
                    reused_short=b['Short'],reused_long=b['Long'],reused_switches=b['Changes'],
                    ordered=info['Digests'][i],short_hash=hashes[0],long_hash=hashes[1],other_hash=hashes[2]))
            need(totals==loans,(totals,loans))
    return records

