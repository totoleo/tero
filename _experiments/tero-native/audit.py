"""Recompute paired results from timed JSON lines, verify work, input, order and snapshots."""
from collections import Counter
import csv, hashlib, itertools, json, random, tempfile
from pathlib import Path
from statistics import median
from summary import read, tables, write, need

E=Path(__file__).resolve().parent
def table(file):
    with file.open(newline="") as f:return list(csv.DictReader(f))
def audit(root):
    plan,data=read(root)
    sheets=tables(plan,data)
    with tempfile.TemporaryDirectory() as t:
        for name,rows in sheets.items():
            if not rows: continue
            f=Path(t)/(name+'.csv')
            write(f,rows)
            need(f.read_bytes()==(root/f.name).read_bytes(),str(root/f.name))
    variants=plan['versions'].split(',')
    order=list(itertools.permutations(variants))
    random.Random(7409).shuffle(order)
    labels=['Server','Client'] if plan.get('rpc') else ['Encode','Decode','Reuse','EditWrite','ReuseEdit']
    sessions=messages=times=tail=0
    for p,cohorts in data.items():
        for seq_id,(seed,(m,obs,tails)) in enumerate(cohorts.items()):
            sessions+=1
            need(m['versions']==variants and m['workers']==plan['workers'] and str(m['cpu'])==str(plan['cpu']),str(root))
            for op in plan['ops']:
                for j in range(plan['rounds']):
                    expected=order[(seq_id*plan['rounds']+j+labels.index(op))%len(order)]
                    actual=tuple(sorted(variants,key=lambda v:obs[v,op,j]['slot']))
                    need(actual==expected,(root,p,seed,op,j,expected,actual))
            times+=len(obs)
            messages+=sum(v['n'] for v in obs.values())
            tail+=sum(v['n'] for v in tails.values())
        if p in ('SpreadLong','WordsSparse') and {'SpreadLong':'Long','WordsSparse':'Words256'}[p] in data:
            same={'SpreadLong':'Long','WordsSparse':'Words256'}[p]
            for seed,(m,_,_) in cohorts.items():
                for key in ['Input','Count','Encoded','InputP50','InputP95','InputP99']:
                    need(m['info'][key]==data[same][seed][0]['info'][key],(p,key,root))
    return sessions,times,messages,tail,len(sheets['gains'])
def main():
    raw=E/'raw'
    acc=[0]*5
    plans=sorted(raw.glob('*/plan.json'))+sorted(raw.glob('horizon*/*/plan.json'))
    plans.extend(sorted((raw/'controls/lifetime').glob('*/plan.json')))
    plans.extend(raw/'controls'/name/'plan.json' for name in ('screen','decision','slots','guardparts','listbands','route','routejoin','signal','items','linear','itemcap','cleanup','listorder','demand','challenge','static','staticappend','schema','roothint','flat','payload','capacity-empty','capacity-fixed','capacity-hot','deep-empty','deep-fixed','deep-hot','cold-empty','cold-fixed','cold-hot','arrival','decay-empty','decay-hot'))
    plans.extend(raw/'shared'/(tool+'-'+mode)/'plan.json' for tool in ('go126','go127') for mode in ('empty','hot'))
    plans.extend([raw/'controls/replicas/plan.json',raw/'controls/stages/plan.json',E/'example/plan.json'])
    import confirm
    plans.extend(raw/'replication'/tool/'plan.json' for tool in ('go126','go127'))
    plans.extend(raw/'confirm'/name/'plan.json' for name in confirm.names)
    for plan in plans:
        r=plan.parent
        counts=audit(r)
        print(r.name,*counts)
        acc=[a+b for a,b in zip(acc,counts)]
    print('TOTAL batches, timed windows, operations across all builds, latency observations, paired comparisons',*acc)
    def diff(v):
        lines=v.read_text().splitlines()
        need('PASS' in lines and any(x.startswith('--- PASS: TestAPIContract_Backend') for x in lines),v)
        return [x for x in lines if x.startswith('DIFF ')]
    base=diff(raw/'differential/base.log')
    need(len(base)==2,'incomplete differential summary')
    for v in sorted((raw/'differential').glob('*.log')):
        need(diff(v)==base,v)
    print(*base,sep='\n')
    import states
    state_ref=states.result(raw/'continuous/release8.log')
    for alias in ('release8','revised'):
        need(states.result(raw/'continuous-guard'/(alias+'.log'))==state_ref,alias)
    for alias in ('release8','countRows'):
        need(states.result(raw/'continuous-count'/(alias+'.log'))==state_ref,alias)
    for check in ('continuous', 'continuous-checkptr','continuous120','continuous127'):
        for alias in ('release8','accepted'):
            need(states.result(raw/check/(alias+'.log'))==state_ref,(check,alias))
    for folder,variants in (('continuous-attached', ('accepted','linkedRows','directRows','pairedRows')),
                            ('continuous-buffers',('accepted','splitNil','both1K')),
                            ('continuous-arena',('accepted','arena64','arena256','arenaAdaptive'))):
        for alias in variants:
            need(states.result(raw/folder/(alias+'.log'))==state_ref,(folder,alias))
    print("Continuous stream: identical digests for 28,672 operations across seven rotation schedules")
    import boundary
    cases=[boundary.result(raw/'boundary'/(alias+'.log')) for alias in ('release8','accepted','revised')]
    cases.extend(boundary.result(raw/'boundary-count'/(alias+'.log')) for alias in ('release8','accepted','countRows'))
    need(all(case==cases[0] for case in cases),'suffix, partial-object or recovery change')
    print('PASS 32,768 complete and 16,384 truncated probes per build at four previous buffer lengths')
    import rowheap, renewal, policy_summary, retention
    def exact_calculation(fn,folder,name='summary.csv'):
        with tempfile.TemporaryDirectory() as temp:
            f=Path(temp)/name
            write(f,fn(raw/folder))
            need(f.read_bytes()==(raw/folder/name).read_bytes(),folder)
    for folder in ('rowheap','lateheap','rotation-heap','wave-heap','accepted-heap','expiry-heap','attached-heap','arena-heap','guard-heap','count-heap'):
        exact_calculation(rowheap.calculate,folder)
    for folder in ('renewal','wave-delay','root-delay','expiry-delay'):
        exact_calculation(renewal.calculate,folder)
    for folder in ('policy','mixed','steady'):
        exact_calculation(policy_summary.compute,folder,'ownership.csv')
    for folder in ('hidden','hidden-root','expiry-hidden','attached-hidden','guard-hidden','count-hidden'):
        memory,cadence=retention.calculate(raw/folder)
        for name,rows in (('summary.csv',memory),('cadence.csv',cadence)):
            with tempfile.TemporaryDirectory() as temp:
                f=Path(temp)/name
                write(f,rows)
                need(f.read_bytes()==(raw/folder/name).read_bytes(),folder)
        if folder in ('guard-hidden','count-hidden'):
            candidate='revised' if folder=='guard-hidden' else 'countRows'
            cad=[r for r in cadence if r['version']==candidate]
            mem=[r for r in memory if r['version']==candidate]
            need(len(cad)==8 and all(r['max_kept']==0 for r in cad),cad)
            need(len(mem)==6 and all(abs(r[k])<64 for r in mem for k in ('after_68_B','after_1024_B')),mem)
        if folder=='attached-hidden':
            need(len(cadence)==16 and all(x['max_kept']==0 for x in cadence),cadence)
            need(len(memory)==12 and all(abs(x[k])<64 for x in memory for k in ('after_68_B','after_1024_B')),memory)
        if folder=='expiry-hidden':
            need(len(cadence)==8 and all(x['version']=='accepted' and x['max_kept']==0 for x in cadence),cadence)
            need(len(memory)==6 and all(abs(x[k])<64 for x in memory for k in ('after_68_B','after_1024_B')),memory)
    import stability
    with tempfile.TemporaryDirectory() as temp:
        output=Path(temp)/'stability.csv'
        write(output,stability.calculate())
        need(output.read_bytes()==(raw/'stability.csv').read_bytes(),'stability')
    import replicas
    exact_calculation(replicas.ratios,'controls/replicas','replicas.csv')
    twin=json.loads((raw/'controls/replicas/builds.json').read_text())
    need(twin['harness']==json.loads((raw/'horizon/identities.json').read_text()),'aligned source')
    controls=table(raw/'controls/replicas/replicas.csv')
    need(len(controls)==16 and all(x['orders']=='24' for x in controls), 'balanced replicas')
    import sample_cpu
    exact_calculation(sample_cpu.data,'cpu')
    exact_calculation(sample_cpu.data,'skew-cpu')
    need(len(table(raw/'skew-cpu/summary.csv'))==10,'shape CPU profiles')
    timing=json.loads((raw/'controls/screen/builds.json').read_text())['geometryAccepted']['aligned']
    need(json.loads((raw/'skew-cpu/config.json').read_text())['harness']['aligned']==timing,'shape CPU program')
    need(len(table(raw/'cpu/summary.csv'))==24,'CPU samples')
    need(json.loads((raw/'cpu/config.json').read_text())['harness']==twin['harness'],'CPU harness')
    import stock
    width_pairs=stock.matching(raw/'stock',raw/'stock-key')
    need(len(width_pairs)==28,'stock control')
    with tempfile.TemporaryDirectory() as temp:
        output=Path(temp)/'equal.csv'
        write(output,width_pairs)
        need(output.read_bytes()==(raw/'stock-key/equal.csv').read_bytes(),'equal input lengths')
    import horizon
    for study,version in (('horizon','go1.26.12'),('horizon127','go1.27.5')):
        exact_calculation(horizon.calculate,study)
        env=json.loads((raw/study/'environment.json').read_text())
        need((env['GOVERSION'],env['GOOS'],env['GOARCH'])==(version,'linux','amd64'),(study,env))
        need(twin['harness']==json.loads((raw/study/'identities.json').read_text()),study)
        summary=table(raw/study/'summary.csv')
        need(len(summary)==12 and all(int(r['pairs'])==24 for r in summary),'duration crossover')
        need(json.loads((raw/study/'long/plan.json').read_text())['scale']==48,study)
    import lifetime
    exact_calculation(lifetime.calculate,'controls/lifetime')
    lt=json.loads((raw/'controls/lifetime/builds.json').read_text())
    need(not lt['smoke'] and lt['original']==twin['harness'] and 'go1.26.12' in lt['toolchain'],'lifetime construction')
    need(len(table(raw/'controls/lifetime/summary.csv'))==24,'lifetime trials')
    import slots
    exact_calculation(slots.calculate,'controls/slots','heap.csv')
    slot_ids=json.loads((raw/'controls/slots/builds.json').read_text())
    need(not slot_ids['smoke'] and slot_ids['original']==twin['harness'],'slot source')
    need(len(table(raw/'controls/slots/heap.csv'))==36,'slot storage')
    import arena_summary
    exact_calculation(arena_summary.calculate,'arena-spikes')
    need(len(table(raw/'arena-spikes/summary.csv'))==60,'arena spikes')
    import advice_trace
    exact_calculation(advice_trace.summary,'advice')
    import geometry
    exact_calculation(geometry.inputs,'geometry','volume.csv')
    import account
    exact_calculation(account.calculate,'controls/account')
    exact_calculation(lambda f:account.calculate(f,['accepted','revised']),'controls/guard-account')
    import listbands
    exact_calculation(listbands.summarize,'controls/listbands','heap.csv')
    import route
    for test,n in (('route',36),('routejoin',32)):
        need(route.verify(raw/'controls'/test)==n,test)
    import guard_parts
    exact_calculation(guard_parts.effects,'controls/guardparts','effects.csv')
    for alias in guard_parts.versions:
        text=(raw/'controls/guardparts'/(alias+'-unit.log')).read_text().splitlines()
        need('PASS' in text and any(x.startswith('--- PASS: TestReuseRowsAlias ') for x in text),alias)
    import item_batch
    print('Partial output at each cut and complete list rows',item_batch.verify(raw/'controls/items'))
    import signal_rows
    print('Checked padded inputs',signal_rows.verify(raw/'controls/signal'))
    for alias in signal_rows.versions:
        rows=(raw/'controls/signal'/(alias+'-unit.log')).read_text().splitlines()
        need('PASS' in rows and any(x.startswith('--- PASS: TestMapListCursor ') for x in rows),alias)
    import list_order
    need(list_order.verify(raw/'controls/listorder')==64,'list order batches')
    import ready_check
    need('PASS sources match the independent retention study' in (raw/'cleanup-verify.log').read_text(),'review-ready source evidence')
    for release in ready_check.compilers:ready_check.verify(raw/'ready-matrix'/release,release)
    import encoder_review
    enc_check=(raw/'encoder-check.log').read_text()
    need(enc_check.count('PASS production sources identical to ')==3 and
          'PASS both orders and full reversal' in enc_check,'patch sources')
    for release in ready_check.compilers:encoder_review.verify(raw/'encoder-matrix'/release,release)
    import empty_review,archetypes,decay_check
    need('PASS append estimator update' in (raw/'decay-review.log').read_text(),'adaptive evidence')
    for release in ready_check.compilers:decay_check.verify(raw/'decay-matrix'/release,release)
    need('PASS isolated append' in (raw/'empty-review.log').read_text(),'append evidence')
    need('PASS patches, review trees and unmodified BenchmarkArchetypes inputs' in (raw/'review-builds.log').read_text(),'review evidence')
    for release in ready_check.compilers:empty_review.verify(raw/'empty-matrix'/release,release)
    print('Unmodified PR #8 benchmarks',archetypes.verify(raw/'archetypes'))
    import list_cleanup
    exact_calculation(list_cleanup.verify,'controls/cleanup','heap.csv')
    import item_cap
    need(item_cap.verify(raw/'controls/itemcap')==9,'child visit limits')
    import linear_items
    need(linear_items.verify(raw/'controls/linear')==8,'unrolled item readers')
    import row_demand
    print('Same fields with unknown I32 first or last',row_demand.verify(raw/'controls/demand'))
    import size_challenge
    print('Matched 64 KiB inputs, known strings and empty tables',size_challenge.verify(raw/'controls/challenge'))
    import static_write
    x,y=(raw/'controls'/k for k in ('static','staticappend'))
    need((x/'schema.json').read_bytes()==(y/'schema.json').read_bytes(),'different schemas')
    need(static_write.verify(x)==static_write.verify(y),'different specialization coverage')
    a,b=[json.loads((folder/'builds.json').read_text())['sources'] for folder in (x,y)]
    for v in static_write.versions:
        need(a[v]['harness']!=b[v]['harness'] and a[v]['generated']==b[v]['generated'] and
             a[v]['library']==b[v]['library'],v)
    left,right=[read(folder)[1] for folder in (x,y)]
    for prof,cohorts in left.items():
        for seed,(m,_,_) in cohorts.items():need(m['info']==right[prof][seed][0]['info'],(prof,seed))
    print('Paired sizing and append input sets',static_write.verify(x))
    import row_payload
    print('Grouped-map list payloads, widths and partial writes',row_payload.verify(raw/'controls/payload'))
    import flat_write
    print('Flat row complete and partial wires',flat_write.verify(raw/'controls/flat'))
    import schema_effect
    exact_calculation(schema_effect.pairs,'controls/schema','matches.csv')
    import root_hint
    exact_calculation(root_hint.pairs,'controls/roothint','matches.csv')
    print('Identical wire schemas',schema_effect.check_unit(raw/'controls/schema'))
    import capacity
    for mode in capacity.modes:
        subdir='controls/capacity-'+mode
        for sheet,rows in capacity.calculate(raw/subdir,mode).items():
            exact_calculation(lambda _:rows,subdir,sheet+'.csv')
    need(capacity.match(raw/'controls')==108,'expected 108 matched input batches across all writer capacities')
    import wrapper_width
    for mode in wrapper_width.modes:
        subdir='controls/deep-'+mode
        for sheet,rows in wrapper_width.calculate(raw/subdir,mode).items():
            exact_calculation(lambda _:rows,subdir,sheet+'.csv')
    need(wrapper_width.match(raw/'controls')==40,'expected 40 matched batches for singleton tests')
    import cold_append,append_account
    for mode in cold_append.modes:
        subdir='controls/cold-'+mode
        for sheet,rows in cold_append.calculate(raw/subdir,mode).items():
            exact_calculation(lambda _:rows,subdir,sheet+'.csv')
    need(cold_append.match(raw/'controls')==108,'expected 108 matched batches for isolated hints')
    exact_calculation(lambda f:append_account.calculate(f,raw/'controls/cold-empty'),'controls/append-account')
    import fresh_append,arrival,decay_study
    for mode in decay_study.modes:
        subdir='controls/decay-'+mode
        for sheet,rows in decay_study.calculate(raw/subdir,mode).items():
            exact_calculation(lambda _:rows,subdir,sheet+'.csv')
    need(decay_study.match(raw/'controls')==96,'expected 96 matched input batches for adaptive hints')
    exact_calculation(lambda f:fresh_append.calculate(f,raw/'controls/decay-empty',decay=True),'controls/fresh-decay')
    exact_calculation(lambda f:fresh_append.calculate(f,raw/'controls/cold-empty'),'controls/fresh-append')
    exact_calculation(lambda f:fresh_append.calculate(f,raw/'controls/arrival',True),'controls/fresh-order')
    for sheet,rows in arrival.calculate(raw/'controls/arrival').items():
        exact_calculation(lambda _:rows,'controls/arrival',sheet+'.csv')
    import shared_append
    for tool in shared_append.toolchains:
        for mode in shared_append.modes:
            subdir='shared/'+tool+'-'+mode
            for sheet,rows in shared_append.calculate(raw/subdir,mode,tool).items():
                exact_calculation(lambda _:rows,subdir,sheet+'.csv')
    need(shared_append.match(raw/'shared')==96,'identical worker traces across four configurations')
    import demand_account
    exact_calculation(demand_account.calculate,'controls/demand-account')
    import replication
    for compiler in ('go126','go127'):
        subdir='replication/'+compiler
        for tag,rows in replication.calculate(raw/subdir).items():
            exact_calculation(lambda _:rows,subdir,tag+'.csv')
    need(replication.same_inputs(raw/'replication')==120,'expected 120 matched inputs')
    confirmation=confirm.across()
    for tag,rows in confirmation.items():
        exact_calculation(lambda _:rows,'confirm',tag+'.csv')
    spec=json.loads((raw/'controls/guard-account/builds.json').read_text())
    guard_proof=json.loads((E/'guard-proof.json').read_text())
    for version in confirm.names:
        summary=json.loads((raw/'confirm'/version/'builds.json').read_text())
        need(summary['patch']==hashlib.sha256((E/'row-guard.patch').read_bytes()).hexdigest(),version)
        for alias,record in guard_proof.items():
            need(record['library']==summary['trees'][alias]['library'],(version,alias))
            if alias!='release8':need(summary['trees'][alias]['complete']==spec[alias]['tree'],(version,alias))
        need(len({v['harness'] for v in summary['trees'].values()})==1,version)
    need('PASS verified compiler' in (raw/'guard-verify.log').read_text(),'guard patch verification')
    for study,tags in [('screen',['admit','proportional']),('decision',['ratio','fit'])]:
        target=raw/'controls'/study
        spec=json.loads((target/'builds.json').read_text())
        need(len({item['aligned'] for item in spec.values()})==1,study)
        for tag in tags:
            lines=(target/(tag+'-unit.log')).read_text().splitlines()
            need('PASS' in lines and any(x.startswith('--- PASS: TestReuseRowsAlias ') for x in lines),(tag,study))
        p,results=read(target)
        need(p['rounds']==6 and len(p['seeds'].split(','))==4 and len(spec)==4,study)
    _,data=read(raw/'controls/screen')
    for line in (raw/'controls/account/geometryAccepted.log').read_text().splitlines():
        if line.startswith('ACCOUNT '):
            _,name,seed,*_,digest=line.split()
            if name in data:
                need(data[name][int(seed)][0]['info']['Digests']==[digest],(name,seed,'instrumented inputs'))
    for a,b in (('accept','accept127'),('accept','clean127'),('mixed','policy'),('horizon/brief','horizon127/brief')):
        _,left=read(raw/a)
        _,right=read(raw/b)
        need(sorted(left)==sorted(right),(a,b))
        for p,cohorts in left.items():
            need(sorted(cohorts)==sorted(right[p]),(a,b,p))
            for seed,(m,_,_) in cohorts.items():
                need(m['info']==right[p][seed][0]['info'],(a,b,p,seed))
    live=table(raw/'chheap/raw.csv')
    for item in table(raw/'chheap/summary.csv'):
        part=[(int(x['after'])-int(x['before']))/int(x['count']) for x in live if all(x[k]==item[k] for k in ('version','fixture','keep'))]
        need(len(part)==4 and abs(median(part)-float(item['median_B']))<1e-5,item)
    for item in table(raw/'strings/heap.csv'):
        log=raw/'strings'/(item['version']+'-'+item['round']+'.log')
        need('HEADER,'+','.join(list(item.values())[2:]) in log.read_text(),log)
    print('Heap checks passed')
    import budget, impact
    with tempfile.TemporaryDirectory() as temp:
        write(Path(temp)/'impact.csv',impact.simulate())
        need((Path(temp)/'impact.csv').read_bytes()==(raw/'impact.csv').read_bytes(),'impact')
        budget.summarize(Path(temp))
        need((Path(temp)/'summary.csv').read_bytes()==(raw/'budget/summary.csv').read_bytes(),'budget')
    for folder in ('bind-live','leaf-heap'):
        src=raw/folder
        expect=Counter()
        logged=Counter()
        for x in table(src/'measure.csv'):
            expect[(x['version']+x['round']+'.log','BIND,'+','.join(list(x.values())[2:]))]+=1
        for f in src.glob('*.log'):
            lines=f.read_text().splitlines()
            need('PASS' in lines,f)
            for line in lines:
                if line.startswith('BIND,'):logged[(f.name,line)]+=1
        need(expect==logged and len(expect)>0,folder)
    def stream(f):
        lines=f.read_text().splitlines()
        need('PASS' in lines and any(x.startswith('--- PASS: TestAPIContract_Backend') for x in lines),f)
        return [x for x in lines if x.startswith('STREAM ')]
    control=stream(raw/'streamdiff/base.log')
    need(len(control)==2,control)
    for f in sorted((raw/'streamdiff').glob('*.log')):
        need(stream(f)==control,f)
    print(*control,sep='\n')
    def passed(file,name):
        lines=file.read_text().splitlines()
        need('PASS' in lines and any(x.startswith('--- PASS: '+name+' ') for x in lines),file)
        return lines
    for alias in ('sizeNil','appendNil','size1K','append1K','splitNil','split1K','check1K','both1K'):
        passed(raw/'buffer-check'/(alias+'.log'),'TestSyntheticOutputBuffers')
    for alias in ('linkedRows','directRows','pairedRows'):
        for case in ('TestReuseRowsAlias','TestReuseRowsDropHiddenStorage','TestReuseRowsInterleave','TestReuseRowsRootSlot'):
            passed(raw/'attached-unit'/(alias+'.log'),case)
    for k in ('preflight','geometry8','geometryAccepted'):
        passed(raw/'geometry-check'/(k+'.log'),'TestSyntheticGeometry')
    def row_values(file,case):
        lines=passed(file,case)
        need(any(x.startswith('--- PASS: TestAPIContract_Backend ') for x in lines),file)
        return [x for x in lines if x.startswith('ROWS ')]
    row_control=row_values(raw/'rowdiff/base.log','TestRowDifferential')
    need(len(row_control)==4 and sum(int(s.split('count=')[1].split()[0]) for s in row_control)==11002,'row tests')
    for f in (raw/'rowdiff').glob('*.log'):
        actual=row_values(f,'TestRowDifferential')
        if f.stem=='allback':
            need(actual[1]!=row_control[1] and actual[0]==row_control[0] and actual[2:]==row_control[2:],f)
        else:need(actual==row_control,f)
    control=row_values(raw/'typed-diff/release8.log','TestTypedRowDiff')
    need(len(control)==2 and sum(int(s.split('count=')[1].split()[0]) for s in control)==2772,control)
    for f in (raw/'typed-diff').glob('*.log'):
        need(row_values(f,'TestTypedRowDiff')==control,f)
    for f in (raw/'typed-unit').glob('*.log'):
        passed(f,'TestReuseRowsAlias')
    for case in ['TestReuseLeafRowsReplace','TestReuseLeafRowsSparse','TestReuseLeafRowsAlias','TestReuseLeafRowsRecovery','TestMapListFreshRows','TestReuseRowsRetireShrunkTables']:
        lines=passed(raw/'typed-unit/delivery.log',case)
        need(sum(s.startswith('--- PASS: '+case+' ') for s in lines)==8,case)
    for sub in ('rowdiff','typed-diff','streamdiff','differential'):
        for v in ('delivery','accepted','revised','countRows'):
            need((raw/sub/(v+'.log')).is_file(),sub)
    for case in ('TestReuseRowsDropHiddenStorage','TestReuseRowsInterleave','TestReuseRowsRootSlot'):
        lines=passed(raw/'root-unit/accepted.log',case)
        need(sum(s.startswith('--- PASS: '+case+' ') for s in lines)==3,case)
    for case in ('TestReuseUnmappedState','TestReusePointerToField','TestReusePointerToSlice','TestReuseNestedSliceOverlap','TestLargeStringSlotOwnership'):
        passed(raw/'safety/storage.log',case)
    for name in ('root','tests'):
        log=(raw/'safety'/(name+'.log')).read_text()
        need('FAIL' not in log and 'ok  ' in log,name)
    need((raw/'safety/passed.txt').read_text().strip()=='storage, root, tests','safety')
    body=(raw/'rowdiff/allback.diff').read_text().split('\n\n')[0].splitlines()
    need(len(body)==14 and sum(int(s.split()[-1]) for s in body)==432,'failed prototype')
    need(all(s.split()[-2]=='failure' and s.split()[4]=='-' for s in body),'prototype differences')
    for name in ['base','baseg127','allback','reviewed','reviewedg127','curvePrefix']:
        need((raw/'rowdiff'/(name+'.log')).is_file(),name)
    for folder,test,n in (('fold-check','TestGroupFold',3),('prefix-check','TestStringPrefixSafety',2),
                          ('word-check','TestShortKeyRoundTrip',4),('reuse-check','TestReuseRowsAlias',3)):
        files=list((raw/folder).glob('*.log'))
        need(len(files)==n,folder)
        for f in files:passed(f,test)
    for build in ('accepted','loopRows','loopFold','loopPacked'):
        for case in ('TestShortKeyRoundTrip','TestStockRows','TestGroupFold','TestMapListCursor'):
            passed(raw/'stock-unit'/(build+'.log'),case)
    interop=list((raw/'interop').glob('*.log'))
    for f in interop:
        lines=passed(f,'TestApacheContainerInterop')
        need(any(s.startswith('--- PASS: TestAPIContract_Backend ') for s in lines),f)
        need(sum('--- PASS: TestApacheContainerInterop/' in x for x in lines)==17,f)
    for name in ['base-jit','native-jit','reviewed-jit','reviewed-reflect','reviewedg127-jit','foldprobeg127-jit','delivery-jit','delivery-reflect','deliveryg127-jit','accepted-jit','accepted-reflect','acceptedg127-jit','joinedRead-jit','joinedAppend-jit','linkedRows-jit','directRows-jit','pairedRows-jit','splitNil-jit','both1K-jit','arenaAdaptive-jit','arena64-jit','loopRows-jit','loopFold-jit','loopPacked-jit','revised-jit','revised-reflect','countRows-jit','countRows-reflect']:
        need((raw/'interop'/(name+'.log')) in interop,name)
    print('Apache interoperability:',len(interop),'runs, 17 cases per run')
    print('Nested row differential verified including the 432 rejected results')
    for name,tests in [('nonwire',['TestReuseUnmappedState']),('overlap',['TestReuseNestedSliceOverlap']),('aliases',['TestReusePointerToField','TestReusePointerToSlice'])]:
        before=(raw/name/'before.log').read_text()
        after=(raw/name/'after.log').read_text()
        need(all('--- FAIL: '+x in before for x in tests) and 'FAIL' not in after and 'ok  ' in after,name)
    for build in ['base','native','reviewed','eager','delivery','accepted','linkedRows','directRows','pairedRows','arena64','arena256','arenaAdaptive','revised','countRows']:
        lines=(raw/'resident'/(build+'.log')).read_text().splitlines()
        size=[line for line in lines if line.startswith('SIZE ')]
        need(len(size)==2 and all(abs(float(x.split('newBytes=')[1].split()[0])-22528)<0.1 and 'newAlloc=2.00' in x for x in size),build)
    for name in ('functional','arm64','go120','go127'):
        source=(raw/'portable'/(name+'.log')).read_text()
        need('--- PASS: TestLargeMapChildOwnership ' in source and 'FAIL' not in source,name)
    need('Original hashes match after every test' in (raw/'optional/guards.log').read_text(),'opt-in')
    checks={
        'jit':['jit-root','jit-tests','focused'],
        'race':['race-root','race-tests'],
        'reflect':['reflect'],
        'vet':['vet-codec','vet-load'],
        'optional':['optional-unit','optional-root','optional-tests'],
        'cross':['cross-linux-amd64','cross-linux-arm64','cross-windows-amd64','cross-linux-386'],
    }
    for name in ('arm64','arm64-probe'):
        checks[name]=[name+'-'+v for v in ('build','unit','build-load','load')]
    refs=json.loads((E/'heads.json').read_text())
    jobs={'go1.26.12':'vet reflect jit race optional arm64 arm64-probe','go1.20.14':'jit race','go1.27.5':'jit race optional cross'}
    guard_ref=json.loads((E/'guard-head.json').read_text())['perf/tero-row-guard']
    count_ref=json.loads((E/'count-head.json').read_text())['perf/tero-row-count']
    proof=json.loads((E/'count-proof.json').read_text())
    need(proof['countRows']['commit']==count_ref and proof['release8']==guard_proof['release8'],'count reference')
    need(proof['countRows']['library']==json.loads((raw/'controls/demand/builds.json').read_text())['sources']['countRows']['library'],'count library')
    need('PASS exact count candidate and tested libraries' in (raw/'count-verify.log').read_text(),'count patch')
    new_cases=['TestReuseDemand','TestReuseDemandVisitLimit','TestReuseDemandOverlap']
    for matrix in ('matrix','review-matrix','guard-matrix','count-matrix'):
      for ver,names in jobs.items():
        for name in names.split():
            s=raw/matrix/ver/name
            if matrix!='matrix':
                expected={'guard-matrix':guard_ref,'count-matrix':count_ref}.get(matrix,refs['test/tero-variable-rows'])
                need((s/'head.txt').read_text().strip()==expected,s)
                need(not (s/'status.txt').read_text(),s)
            need((s/'version.txt').read_text().startswith('go version '+ver+' '),s)
            need((s/'passed.txt').read_text().splitlines()==checks[name],s)
            for t in checks[name]:
                lines=(s/(t+'.log')).read_text().splitlines()
                need(not any(x.startswith(('FAIL','--- FAIL:')) for x in lines),s/t)
                if t in ('focused','optional-unit','arm64-unit','arm64-probe-unit'):
                    for case in ('TestShortStringsCommit','TestLargeStringSlotOwnership','TestReuseNestedSliceOverlap','TestReusePointerToSlice','TestReusePointerToField'):
                        need(any(x.startswith('--- PASS: '+case+' ') for x in lines),(s,t,case))
                    if matrix=='count-matrix':
                        for case in new_cases:
                            need(any(x.startswith('--- PASS: '+case+' ') for x in lines),(s,t,case))
                    if matrix=='guard-matrix':
                        for case in ('TestReuseRowsShrink','TestReuseRowsInputSize'):
                            need(any(x.startswith('--- PASS: '+case+' ') for x in lines),(s,t,case))
                    if matrix!='matrix':
                        for case in ('TestReuseRowsDropHiddenStorage','TestReuseRowsInterleave','TestReuseRowsRootSlot','TestReuseRowsStorage','TestReuseRowsPartial','TestReuseRowsBound','TestReuseRowsAlias','TestReuseRowsNestedStorage','TestReuseUnmappedState','TestReuseTaggedContainer','TestReuseRowsRetireShrunkTables','TestMapListFreshRows','TestReuseRowsDropLargeTable','TestReuseLeafRowsReplace','TestReuseLeafRowsAlias','TestReuseLeafRowsRecovery','TestReuseLeafRowsSparse'):
                            need(any(x.startswith('--- PASS: '+case+' ') for x in lines),(s,t,case))
                if matrix!='matrix' and t in ('reflect','arm64-load','arm64-probe-load'):
                    need(any(x.startswith('--- PASS: TestApacheContainerInterop ') for x in lines),(s,t))
                    need(sum('--- PASS: TestApacheContainerInterop/' in x for x in lines)==17,(s,t))
                    need(any(x.startswith('--- PASS: TestSyntheticGeometry ') for x in lines),(s,t))
                if t in ('optional-unit','arm64-probe-unit'):
                    need(any(x.startswith('--- PASS: TestTeroReadOnlyGroups ') for x in lines),(s,t))
    suites=[]
    for ver in jobs:
        lines=(raw/'review-matrix'/ver/'jit/focused.log').read_text().splitlines()
        cases=sorted(x.split()[2] for x in lines if x.startswith('--- PASS: Test'))
        need(len(cases)==len(set(cases))==28,ver)
        guarded=(raw/'guard-matrix'/ver/'jit/focused.log').read_text().splitlines()
        need(sorted(x.split()[2] for x in guarded if x.startswith('--- PASS: Test'))==
             sorted(cases+['TestReuseRowsShrink','TestReuseRowsInputSize']),ver)
        counted=(raw/'count-matrix'/ver/'jit/focused.log').read_text().splitlines()
        need(sorted(x.split()[2] for x in counted if x.startswith('--- PASS: Test'))==sorted(cases+new_cases),ver)
        suites.append(cases)
    need(suites[0]==suites[1]==suites[2],'same JIT test cases on all Go versions')
    for fn in ('pr6-incompatible.log','legacy6-incompatible.log'):
        text=(raw/fn).read_text()
        need('--- FAIL: TestSyntheticCompatibility/Nested' in text and 'Nested/ShortI32: read 29/5869' in text,fn)
    gitlog=(raw/'git-verify.log').read_text()
    need(gitlog.count('PASS ')>=13,'patches')
    need('PASS public surface and module files untouched' in gitlog,'public API')
    for name in ('safety.patch','review.patch','series','review-code.patch','Git bundle','lab-string-prefix.patch','eager.patch','eager-code.patch','eager-series','complete.patch','all-series','geometry.patch','synthetic-only.patch','bench-series','review-first.patch','performance-after.patch'):
        need('PASS '+name+' ' in gitlog,name)
    branches=json.loads((E/'heads.json').read_text())
    need(branches['perf/tero-deep-reuse'][:7] in gitlog,'review commit')
    need(branches['fix/tero-reuse-safety'][:7] in gitlog,'safety commit')
    need(branches['perf/tero-eager-rows'][:7] in gitlog,'delivery commit')
    need(branches['test/tero-synthetic-only'][:7] in gitlog,'test only commit')
    need(branches['test/tero-variable-rows'][:7] in gitlog,'workload commit')
    source_log=(raw/'source-check.log').read_text()
    versions=json.loads((E/'sources/index.json').read_text())
    need('Verified complete source hashes for '+str(len(versions))+' variants' in source_log,'source recovery')
    for branch in ('PR8','perf/tero-eager-rows'):
        need('LIB '+branches[branch]+' ' in source_log,branch)
    need('PASS identical timed paths after explicit registration check' in source_log,'identical workload')
    for study in ('screen','decision'):
        need('PASS '+study+' workload and codec source identities' in source_log,study)
    for check in (lt,slot_ids):
        need(all(row['library'] in source_log for row in check['trees'].values()),'target control library identity')
    for patch in ('synthetic-only','review-first','complete'):
        log=raw/'direct'/(patch+'.log')
        for case in ('APIContract_Backend','APIContract_AppendObjectApacheRead','APIContract_ApacheFramesAndCopyLifetime',
                     'APIContract_ReusableRecoveryAfterTruncation','SyntheticSchedule','SyntheticCompatibility',
                     'SyntheticWeights','SyntheticSpread','SyntheticGeometry','SyntheticRPC','ApacheContainerInterop'):
            lines=passed(log,'Test'+case)
        need(sum('--- PASS: TestApacheContainerInterop/' in x for x in lines)==17,log)
        for name,ops,rate in (('Mix',('Encode','Decode','Reuse','EditWrite','ReuseEdit'),'messages/s'),
                             ('RPC',('Server','Client'),'rpc/s')):
            for profile in ('Fleet','Plus5','Plus20'):
                for key in ops:
                    label='BenchmarkSynthetic'+name+'/'+profile+'/'+key
                    part=[s for s in lines if s.startswith(label) and rate in s and s.split()[0].split('-')[0]==label]
                    need(len(part)==1 and int(part[0].split()[1])==1,(log,label))
    for case in ('TestReuseUnmappedState','TestReusePointerToField','TestReusePointerToSlice','TestReuseNestedSliceOverlap','TestLargeStringSlotOwnership'):
        passed(raw/'safety-only/storage.log',case)
    for name in ('root','tests'):
        s=(raw/'safety-only'/(name+'.log')).read_text()
        need('FAIL' not in s and 'ok  ' in s,name)
    need((raw/'safety-only/passed.txt').read_text().strip()=='storage, root, tests','safety-only')
    for name in ('root','tests'):
        s=(raw/'safety-bench'/(name+'.log')).read_text()
        need('FAIL' not in s and 'ok  ' in s,name)
    need((raw/'safety-bench/passed.txt').read_text().strip()=='storage, root, tests','safety-bench')
    for name in ('accept','mixed','geometry','buffers','samecalls','grouped','joined','arena','stock-key'):
        s=(raw/'reruns'/(name+'.log')).read_text()
        need('Verified inputs for 1 batches.' in s and 'Smoke run only.' in s,name)
    for study in ('screen','decision'):
        need('PASS paired input digests and completed work' in (raw/'reruns'/(study+'.log')).read_text(),study)
    need('needs a private Go overlay' in (raw/'reruns/probe-guard.log').read_text(),'overlay guard')
    need('PASS resume 2 unchanged batches, 1 new batch, wrong plan and completed output rejected' in
         (raw/'resume-cli.log').read_text(),'resume protection')
    cli=(raw/'cli-check.log').read_text()
    for key in ('16 invalid configurations','one-custom sized','two-custom append','both-custom both','custom-skew '):
        need('PASS '+key in cli,key)
    need('PASS all three measured patch stages' in source_log,'three stages')
    import resume_sections
    for record in sorted(raw.rglob('resume-sections*.json')):
        print('Binary sections after a restart',record.relative_to(raw),resume_sections.verify(record.parent,record))
    review=json.loads((raw/'controls/stages/builds.json').read_text())
    need(len(set(x['harness'] for x in review.values()))==1 and len(set(x['library'] for x in review.values()))==3,review)
    need('PASS stock Go only' in source_log,'stock sources')
    need(source_log.count('only BenchmarkSyntheticMix registration differs')==5,'benchmark registration')
    need(twin['harness']['aligned'] in source_log,'recovered benchmark identity')
    import subprocess,sys
    subprocess.run([sys.executable,'-B',E/'check_cli.py',E/'example'],check=True)
    import encoder_checks
    print('Encoder choices',encoder_checks.check(raw/'controls/encoder-cli'))
    subprocess.run([sys.executable,'-B',E/'check_cli.py',*(raw/'controls/encoder-cli'/k for k in encoder_checks.cases)],check=True)
    print('Review choices',encoder_checks.check(raw/'controls/review-cli',True))
    subprocess.run([sys.executable,'-B',E/'check_cli.py',*(raw/'controls/review-cli'/k for k in encoder_checks.review_cases)],check=True)
    import row_permutation
    dirs=[raw/'controls/arrival-cli'/k for k in row_permutation.modes]
    trial=raw/'controls/arrival-cli/adaptive'
    need(json.loads((trial/'experiment.json').read_text())['candidate']=='adaptive','adaptive simulation')
    subprocess.run([sys.executable,'-B',E/'check_cli.py',trial],check=True)
    need(row_permutation.compare(dirs)==(3,3),'command line reordering')
    subprocess.run([sys.executable,'-B',E/'check_cli.py',*dirs],check=True)
    import recipe,field_checks
    import series_checks
    print('Independent ordered CLI batches',series_checks.check(raw/'controls/list-cli'))
    subprocess.run([sys.executable,'-B',E/'check_cli.py',*(raw/'controls/list-cli'/k for k in series_checks.names)],check=True)
    import buffer_checks
    print('Independent CLI buffers',buffer_checks.check(raw/'controls/output-buffers'))
    subprocess.run([sys.executable,'-B',E/'check_cli.py',*(raw/'controls/output-buffers'/k for k in [*buffer_checks.cases,*buffer_checks.views])],check=True)
    print('Independent CLI inputs',field_checks.check(raw/'controls/fields'))
    subprocess.run([sys.executable,'-B',E/'check_cli.py',*(raw/'controls/fields'/k for k in field_checks.runs)],check=True)
    need((E/'recipe.html').read_text(encoding='utf-8')==recipe.generate(),'offline recipe weights')
    fixture=json.loads((E/'example/experiment.json').read_text())
    need(not fixture['smoke'] and fixture['weights']=='51,28,11,10' and fixture['shapes']=='50,30,20','example weights')
    need(len(table(E/'example/comparison.csv'))==41,'example contrasts')
    need(fixture['candidate']=='guard','example guard')
    for name in ('release8','revised','append8','appendRevised'):
        library=json.loads((E/'example/identities.json').read_text())[name]['library']
        need(library in (raw/'guard-verify.log').read_text(),(name,'example library'))
    print('Verified source trees, benchmarks from patches, standalone safety tests and replay smoke runs')
    print('Controls, ownership tests, differential checks, build and validation logs verified')
    import findings
    if (E/'FINDINGS.md').exists():
        need(findings.build()==(E/'FINDINGS.md').read_text(encoding='utf-8'),'published tables')
    if (E/'SHA256SUMS').exists():
        for line in (E/'SHA256SUMS').read_text().splitlines():
            h,name=line.split('  ',1)
            need(hashlib.sha256((E/name).read_bytes()).hexdigest()==h,name)
        print('Checksums verified')
if __name__=='__main__':main()
