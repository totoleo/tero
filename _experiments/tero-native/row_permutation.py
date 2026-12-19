"""Reorder nested frames within each service and type while preserving all message contents."""
from pathlib import Path
import re,subprocess
from summary import need
lab=Path(__file__).resolve().parent
modes=('original','reverse','shuffle')
kinds=('ShortI32','GroupedMaps','TenLists')

def install(repo):
    def one(text,old,new):
        need(text.count(old)==1,old)
        return text.replace(old,new)
    td=repo/'tests'
    helper=td/'synthetic_permutation_test.go'
    helper.write_bytes((lab/'cases/permutation_test.go.txt').read_bytes())
    source=td/'synthetic_data_test.go'
    text=one(source.read_text(),'type simProfile struct {','type simProfile struct {\n RowOrder string `json:"row_order"`')
    text=one(text,'type simTrace struct {','type simTrace struct {\n flow simPermutation')
    source.write_text(one(text,'hash := sha256.New()','trace.flow=simReorderRows(trace.frames,p.RowOrder,seed)\n hash := sha256.New()'))
    info=td/'simlab_linux_test.go'
    text=one(info.read_text(),'type labInfo struct {','type labInfo struct {\n Flows []simPermutation')
    key='m.Digests = append(m.Digests, t.digest)'
    info.write_text(one(text,key,key+'\n m.Flows=append(m.Flows,t.flow)'))
    subprocess.run(['gofmt','-w',source,helper,info],check=True)

def verify(plan,data):
    rows=[]
    for profile,byseed in data.items():
        mode=plan['config']['profiles'][profile].get('row_order')
        if not mode:continue
        need(mode in modes,profile)
        for seed,(m,_,_) in byseed.items():
            info=m['info']
            total=sum(info['ByType'].get(k,[0])[0] for k in kinds)
            need(len(info['Flows'])==plan['workers'],profile)
            for worker,(flow,ordered) in enumerate(zip(info['Flows'],info['Digests'])):
                need(all(re.fullmatch('[0-9a-f]{64}',flow[k]) for k in ('Original','Outside','Members')),profile)
                count=flow['Count']
                need(sum(flow[k] for k in ('Larger','Equal','Smaller'))==count and count*plan['workers']==total,profile)
                if mode=='original' or count<2:need(flow['Original']==ordered,profile)
                rows.append(dict(profile=profile,mode=mode,seed=seed,worker=worker,nested=count,
                          larger=flow['Larger'],smaller=flow['Smaller'],equal=flow['Equal'],
                          original=flow['Original'],ordered=ordered,other=flow['Outside'],members=flow['Members']))
    return rows

def compare(folders):
    """Cross-check independently recorded CLI runs. The only input difference allowed is the order."""
    import json
    from summary import read
    common=None
    selection={}
    workload=None
    for directory in folders:
        plan,data=read(directory)
        options=json.loads((directory/'experiment.json').read_text())
        mode=options.pop('row_order')
        need(mode in modes and mode not in selection,mode)
        if common is None:common=options
        need(options==common,'different simulation options')
        rows=verify(plan,data)
        need(rows and all(r['mode']==mode for r in rows),'different order')
        bykey={(r['profile'],r['worker'],r['seed']):r for r in rows}
        selection[mode]=bykey
        facts={k:{seed:{field:meta['info'][field] for field in
                       ('Count','Encoded','Edited','Input','ByType','ByService','Evolved','Loan','LoanKinds')}
                     for seed,(meta,_,_) in obs.items()} for k,obs in data.items()}
        if workload is None:workload=facts
        need(workload==facts,'work changed')
    need(set(selection)==set(modes),'supply all three runs')
    changed=0
    for key in selection['original']:
        a,b,c=[selection[k][key] for k in modes]
        for k in ('original','other','members','nested'):
            need(a[k]==b[k]==c[k],(key,k))
        need(a['larger']==b['smaller'] and a['smaller']==b['larger'] and a['equal']==b['equal'],key)
        changed+=int(len({r['ordered'] for r in [a,b,c]})==3)
    return changed,len(selection['original'])

if __name__=='__main__':
    import sys
    n,total=compare([Path(x) for x in sys.argv[1:]])
    print('PASS',total,'matching batches,',n,'with three distinct orders')
