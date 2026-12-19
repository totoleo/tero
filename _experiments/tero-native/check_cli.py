"""Local argument and reproducibility checks. Does not need a compiler or network."""
import csv,json,subprocess,sys,tempfile
from pathlib import Path
from summary import read,need,write,tables
from client_report import html
from simulate import verify,make_config
from run import COST,OPS
from itertools import permutations
from types import SimpleNamespace
import random
import patch_choices

def split(weights,n):
    denom=sum(weights.values())
    shares={k:divmod(n*w,denom) for k,w in weights.items()}
    extra=n-sum(v[0] for v in shares.values())
    winners=sorted(shares,key=lambda k:(-shares[k][1],k))[:extra]
    return {k:v[0]+int(k in winners) for k,v in shares.items() if v[0] or k in winners}

def verify_schedule(plan,data,opts):
    req=SimpleNamespace(**opts)
    cfg=make_config(req)
    versions={'sized':['release8','accepted'],'append':['append8','appendAccepted'],
              'both':['release8','accepted','append8','appendAccepted']}[req.writer]
    if getattr(req,'candidate','rows')=='guard':
        versions=[{'accepted':'revised','appendAccepted':'appendRevised'}.get(v,v) for v in versions]
    if getattr(req,'candidate','rows')=='count':
        versions=[{'accepted':'countRows','appendAccepted':'appendCount'}.get(v,v) for v in versions]
    if getattr(req,'candidate','rows') in patch_choices.versions:
        versions=[{'accepted':req.candidate,'appendAccepted':'append'+req.candidate.title()}.get(v,v) for v in versions]
    seeds=list(map(int,req.seeds.split(',')))
    if req.smoke:seeds=seeds[:1]
    rounds,scale=(2,.2) if req.smoke else (req.rounds,req.scale)
    need(plan['config']==cfg and plan['profiles'].split(',')==list(cfg['profiles']),'recipe')
    need(plan['versions'].split(',')==versions and plan['ops']==['Encode','Reuse','ReuseEdit'],'calls')
    need(plan['seeds']==','.join(map(str,seeds)) and (plan['rounds'],plan['scale'])==(rounds,scale),'run length')
    need((plan['workers'],plan['cpu'],plan['tail'])==(req.workers,req.cpu,0 if req.smoke or req.workers>1 else 4),'worker settings')
    order=list(permutations(versions))
    random.Random(7409).shuffle(order)
    cost=dict(zip(OPS,COST['Fleet']))
    cost['ReuseEdit']=cost['EditWrite']
    for profile,streams in data.items():
        service=split(cfg['profiles'][profile]['weights'],req.batch)
        types={}
        for k,size in service.items():
            for name,n in split(cfg['services'][k],size).items():
                types[name]=types.get(name,0)+n
        for si,seed in enumerate(seeds):
            m,obs,_=streams[seed]
            need((m['versions'],m['workers'],m['cpu'])==(versions,req.workers,req.cpu),'frame')
            info=m['info']
            for field,distribution in [('ByService',service),('ByType',types)]:
                need({k:v[0] for k,v in info[field].items()}=={k:n*req.workers for k,n in distribution.items()},(profile,seed,field))
            need(info['Evolved']==(req.batch*req.evolve//100)*req.workers,(profile,seed,'evolve'))
            if getattr(req,'unknown','none')!='none':
                nested=[types.get(name,0) for name in ('ShortI32','GroupedMaps','TenLists')]
                pad=sum(n//2 for n in nested)*req.workers
                mark=sum(nested)*req.workers if req.unknown in ('tail','front') else 0
                need((info['PaddedFrames'],info['MarkedFrames'],info['ExtraBytes'])==
                     (pad,mark,(7+16384)*pad+7*mark),(profile,seed,'field order'))
            for op in plan['ops']:
                count=info['Count']*max(1,round(cost[op]*scale*1000*req.workers/info['Count']))
                for j in range(rounds):
                    seq=order[(si*rounds+j+OPS.index(op))%len(order)]
                    for slot,v in enumerate(seq):
                        row=obs[v,op,j]
                        need((row['slot'],row['n'])==(slot,count),(profile,seed,op,j,v,'timing order or work'))

lab=Path(__file__).resolve().parent
def run(out,args,ok=False):
    status=subprocess.run([sys.executable,'-B',lab/'simulate.py',out,*args],text=True,capture_output=True)
    need(status.returncode==(0 if ok else 2),(args,status.stderr))

with tempfile.TemporaryDirectory() as td:
    root=Path(td)
    for i,args in enumerate((['--weights','1,2,3'],['--weights','0,0,0,0'],['--weights','-1,2,3,4'],
                            ['--shapes','1,0,1000001'],['--reuse','0,00'],['--reuse','1.5'],
                            ['--reuse','101'],['--reuse','OnlyLong'],['--seeds','33,33'],['--scale','nan'],
                            ['--batch','32','--burst','33'],['--evolve','-1'],['--workers','0'],
                            ['--row-order','unknown'],['--geometry','broken'],['--writer','nonsense'])):
        out=root/str(i)
        run(out,[*args,'--config-only'])
        need(not out.exists(),args)
    for value in ('-1','0.75','None','1;false','18446744073709551616'):
        run(root/'bad-buffer',['--config-only','--buffer',value])
    for value in ('hot','0','17','1024','65537'):
        run(root/('buffer-'+value),['--config-only','--buffer',value],True)
    for value in ['-1','20001','0.2','abc']:
        run(root/'bad-run',['--config-only','--list-run',value])
    for value in [0,1,8,64,20000]:
        here=root/('run-'+str(value))
        run(here,['--config-only','--list-run',str(value)],True)
        need(all(v['list_run']==value for v in json.loads((here/'config.json').read_text())['profiles'].values()),value)
    for order in ('original','reverse','shuffle'):
        here=root/('order-'+order)
        run(here,['--config-only','--row-order',order],True)
        need(all(v['row_order']==order for v in json.loads((here/'config.json').read_text())['profiles'].values()),order)
    run(root/'bad-schema',['--config-only','--schema','wrong'])
    for view in ('solo','scalar','init','rpc'):
        root_view=root/view
        run(root_view,['--config-only','--schema',view],True)
        need(all(r['view']==view for r in json.loads((root_view/'config.json').read_text())['profiles'].values()),view)
    run(root/'unknown',['--config-only','--unknown','wrong'])
    for mode in ('pad','tail','front'):
        out=root/('fields-'+mode)
        run(out,['--config-only','--unknown',mode],True)
        need(all(r.get('unknown')==mode for r in json.loads((out/'config.json').read_text())['profiles'].values()),mode)
    print('PASS three optional field-order modes and one additional rejected mode')
    args=['--config-only','--weights','0,0,0,1','--shapes','5,2,3','--batch','1600','--burst','8',
          '--reuse','0,25,33,100,OnlyNested,OnlyGroups,EscapeNested','--geometry','wide','--spread']
    run(root/'a',args,True)
    run(root/'b',args,True)
    a=(root/'a/config.json').read_bytes()
    need(a==(root/'b/config.json').read_bytes(),'nondeterministic recipe')
    j=json.loads(a)
    need(j['services']['Nested']=={'GroupedMaps':2,'ShortI32':5,'TenLists':3},j)
    need(len(j['profiles'])==7 and all(x['weights']=={'Nested':1} and x['geometry']=='wide'
                                     for x in j['profiles'].values()),j)
    run(root/'a',args)
    need(a==(root/'a/config.json').read_bytes(),'overwrote an existing recipe')
    print('PASS 16 invalid configurations, two deterministic generations and existing-path protection')

for arg in sys.argv[1:]:
    folder=Path(arg)
    plan,data=read(folder)
    with tempfile.TemporaryDirectory() as out:
        output=Path(out)
        for key,stats in tables(plan,data).items():
            if stats:
                name=key+'.csv'
                write(output/name,stats)
                need((folder/name).read_bytes()==(output/name).read_bytes(),name)
        verify(folder,output,quiet=True)
        extra=['leverage.csv'] if plan['tail'] and plan['workers']==1 else []
        if len(plan['seeds'].split(','))>=6:extra+=['by-seed.csv','seed-summary.csv']
        if "list_run" in next(iter(plan['config']['profiles'].values())):extra+=['list-order.csv']
        if "row_order" in next(iter(plan['config']['profiles'].values())):extra+=['row-order.csv']
        for name in ['workload.csv','comparison.csv',*extra]:
            need((folder/name).read_bytes()==(output/name).read_bytes(),name)
    report=(folder/'result.html').read_text(encoding='utf-8')
    need(report==html(folder) and '<script' not in report and 'http://' not in report and 'https://' not in report,folder)
    if (folder/'identities.json').exists():
        ids=json.loads((folder/'identities.json').read_text())
        versions=plan['versions'].split(',')
        need(set(ids)==set(versions),versions)
        for a,b in zip(versions[::2],versions[1::2]):
            need(ids[a]['harness']==ids[b]['harness'] and ids[a]['library']!=ids[b]['library'],(a,b))
        if len(versions)==4:
            for a,b in zip(versions[:2],versions[2:]):
                need(ids[a]['library']==ids[b]['library'] and ids[a]['harness']!=ids[b]['harness'],(a,b))
    opts=json.loads((folder/'experiment.json').read_text())
    if opts.get('candidate') in patch_choices.versions:
        patch_choices.verify(opts['candidate'],opts['heads'],json.loads((folder/'identities.json').read_text()))
    if opts.get('candidate') in ('guard','count'):
        proof=json.loads((lab/(opts['candidate']+'-proof.json')).read_text())
        ids=json.loads((folder/'identities.json').read_text())
        for alias,r in ids.items():
            source={'appendRevised':'revised','appendCount':'countRows','append8':'release8'}.get(alias,alias)
            branch='PR8' if source=='release8' else 'perf/tero-row-'+opts['candidate']
            need(source==r['snapshot'] and r['library']==proof[source]['library']
                 and opts['heads'][branch]==proof[source]['commit'],(alias,'source identity'))
    if 'identity' in plan:
        from simulate import measurement_key
        env=json.loads((folder/'environment.json').read_text())
        ids=json.loads((folder/'identities.json').read_text())
        need(measurement_key(opts,env,ids)==plan['identity'],(arg,'measurement identity'))
    verify_schedule(plan,data,opts)
    need(opts['aliases']==plan['versions'].split(','),arg)
    need(plan['config']==json.loads((folder/'config.json').read_text()),arg)
    with (folder/'workload.csv').open() as f: rows=list(csv.DictReader(f))
    for group in ('ByType','ByService'):
        subset=[x for x in rows if x['group']==group]
        sessions=next(iter(data.values()))
        need({int(x['seed']) for x in subset}==set(sessions),group)
        for seed,(m,_,_) in sessions.items():
            reported=[x for x in subset if int(x['seed'])==seed]
            info=m['info']
            need(len(reported)==len(info[group]),group)
            for x in reported:
                n,b=info[group][x['name']]
                need((n,b)==(int(x['messages']),int(x['input_B'])),x)
                # Percentages are rounded once per row to six decimal places.
                need(float(x['message_pct'])==round(100*n/info['Count'],6),x)
                need(float(x['byte_pct'])==round(100*b/info['Input'],6),x)
            for k,key in [('messages','Count'),('input_B','Input')]:
                need(sum(int(x[k]) for x in reported)==info[key],(group,seed))
    with (folder/'comparison.csv').open() as f: compare=list(csv.DictReader(f))
    need({x['operation'] for x in compare}=={'Encode','Reuse','ReuseEdit'},arg)
    need(all(0<float(x['gain']) for x in compare),arg)
    print('PASS',folder.name,opts['writer'],len(data),'profiles,',len(compare),'comparisons')
