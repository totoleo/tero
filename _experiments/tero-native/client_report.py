"""Render an offline summary of one custom run. No active content or external assets."""
from collections import defaultdict
import csv, json
from html import escape
from pathlib import Path
from statistics import median
from summary import read, need, interval
import leverage

names={'release8':'PR #8 · 量长写入','accepted':'候选 · 量长写入','append8':'PR #8 · 追加','appendAccepted':'候选 · 追加',
       'revised':'按长度调整复用 · 量长写入','appendRevised':'按长度调整复用 · 追加',
       'countRows':'按行数回收 · 量长写入','appendCount':'按行数回收 · 追加'}
import patch_choices
for key,(sized,appended) in patch_choices.versions.items():
    names[sized]=patch_choices.labels[key]+' · 量长写入'
    names[appended]=patch_choices.labels[key]+' · 追加'
labels={'OnlyNested':'仅额外嵌套','OnlyGroups':'仅分组与十层列表','EscapeNested':'额外嵌套独立','-':'不适用','R0':'全部独立','R100':'全部复用'}
operations={'ReuseEdit':'解码、修改和写回','Reuse':'完整解码','Encode':'完整编码'}
services={'Gateway':'网关','Feed':'列表','Batch':'批处理','Nested':'额外嵌套'}

def load(folder):
    plan,raw=read(folder)
    cfg=json.loads((folder/'experiment.json').read_text())
    env=json.loads((folder/'environment.json').read_text())
    with (folder/'comparison.csv').open() as f: rows=list(csv.DictReader(f))
    first=next(iter(raw))
    by_seed={}
    if len(raw[first])>=6:
        from seed_rates import calculate
        by_seed={(x['profile'],x['op'],x['base'],x['candidate']):x
                 for x in calculate(plan,raw)['seed-summary']}
        cols_equal=len({tuple(m['info']['Digests']) for m,_,_ in raw[first].values()})<len(raw[first])
    counts=defaultdict(lambda:[0,0])
    for m,_,_ in raw[first].values():
        info=m['info']
        for group in ('ByType','ByService'):
            for key,(n,b) in info[group].items():
                counts[group,key][0]+=n
                counts[group,key][1]+=b
    cols={}
    for name in ('ByType','ByService'):
        values={k:t for (g,k),t in counts.items() if g==name}
        total,volume=map(sum,zip(*values.values()))
        cols[name]=sorted(((k,n,b,100*n/total,100*b/volume) for k,(n,b) in values.items()),key=lambda x:-x[2])
    if cfg.get('unknown','none')!='none':
        cols['fields']=[sum(v[0]['info'][k] for v in raw[first].values())
                        for k in ('PaddedFrames','MarkedFrames','ExtraBytes')]
    if 'row_order' in cfg:
        import row_permutation
        checks=[x for x in row_permutation.verify(plan,raw) if x['profile']==first]
        cols['nested_flow']=[sum(x[k] for x in checks) for k in ('nested','larger','smaller','equal')]
    if "list_run" in cfg:
        import list_series
        groups=defaultdict(list)
        for row in list_series.verify(plan,raw):groups[row["profile"][5:]].append(row)
        cols['order']=groups
    result=defaultdict(list)
    for r in rows:
        op,a,b=r['operation'],r['base'],r['candidate']
        policy=r['strategy']
        profile=first if policy=='-' else 'Trial'+policy
        tests=[]
        for seed,(m,obs,_) in raw[profile].items():
            need(m['info']['Digests']==raw[first][seed][0]['info']['Digests'],(profile,seed))
            for i in range(plan['rounds']):
                x,y=obs[a,op,i],obs[b,op,i]
                need(x['wire']==y['wire'] and x['n']==y['n'],(profile,seed,i))
                tests.append((x,y))
        gains=[x['wall']/y['wall'] for x,y in tests]
        need(int(r['pairs'])==len(tests) and abs(float(r['gain'])-median(gains))<=1e-6,r)
        low,high=interval(gains)
        for v,key in ((low,'low'),(high,'high')):
            need((v is None and r[key]=='') or (v is not None and abs(v-float(r[key]))<=1e-6),key)
        zero=[sum(p[j]['gc']==0 for p in tests) for j in (0,1)]
        slot=sum(x['slot']<y['slot'] for x,y in tests)
        for left_first,label in ((True,'left_first'),(False,'right_first')):
            selected=[v for v,(x,y) in zip(gains,tests) if (x['slot']<y['slot'])==left_first]
            r[label]=median(selected) if selected else None
        r['uncovered']=op!='Encode' and max(zero)*2>=len(tests)
        if by_seed:
            r['cluster']=by_seed[profile,op,a,b]
            r['repeated_input']=cols_equal
        result[op,a,b].append((r,zero,slot))
    return plan,cfg,env,cols,result,leverage.estimate(plan,raw)

def html(folder):
    p,c,e,cols,data,shares=load(folder)
    h=lambda s:escape(str(s),quote=True)
    seeds=p['seeds'].split(',')
    windows=len(seeds)*p['rounds']
    smoke=c['smoke']
    n=sum(x[1] for x in cols['ByService'])
    size=sum(x[2] for x in cols['ByService'])
    title='Tero 合成负载实测'
    document=['''<!doctype html><html lang="zh-CN"><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<title>Tero 合成负载</title><style>
:root{color-scheme:light;--ink:#202b36;--accent:#076955;--muted:#526377}
*{box-sizing:border-box}body{margin:0;color:var(--ink);background:#f4f5f1;font:16px/1.62 system-ui,sans-serif}
main{max-width:1220px;margin:auto;padding:4vw 3vw}article,details{background:white;border:1px solid #d8deda;border-radius:10px;padding:16px 22px;margin:14px 0}
h1,h2{line-height:1.25;letter-spacing:-.03em}h2{margin-top:32px}summary,b{font-weight:650}
summary{cursor:pointer}p,footer{color:var(--muted)}small{font-size:.88em}strong,.good{color:var(--accent)}
.warn,.slow{color:#a33e18}.warn{background:#fff1e4;border-left:3px solid #bc5622;padding:10px 14px}
.scroll{overflow:auto}table{border-collapse:collapse;min-width:100%;white-space:nowrap;font-variant-numeric:tabular-nums;font-size:15px}
th,td{border-bottom:1px solid #ebedeb;text-align:right;padding:9px}th{font-weight:550;color:var(--muted)}
td:first-child,th:first-child{text-align:left;position:sticky;left:0;background:white}
td:first-child{font-weight:500}i{display:block;width:100%;min-width:140px;height:5px;background:#e4ebe8}i span{display:block;background:#197460;height:100%}.volume span{background:#456896}
a{color:var(--accent)}.minor{font-size:.9em}.caps{letter-spacing:.12em;font-weight:700;color:var(--accent)}
@media(max-width:640px){article,details{padding:10px}body{font-size:15px}table{font-size:14px}h1{font-size:26px}}
@media print{.scroll{overflow:visible}table{font-size:9px}th,td{padding:3px}body{background:white}details{break-inside:avoid}}
</style><body><main>''']
    add=document.append
    add(f'<div class="caps">TERO　/　{h(e["GOVERSION"])}　{h(e["GOOS"])} {h(e["GOARCH"])}</div><h1>{title}</h1>')
    if smoke:add('<p class="warn">冒烟检查。用于核对构建和输入，不能据此判断性能。</p>')
    if not smoke and len(seeds)<3:add('<p class="warn">独立种子较少，请在更多输入上复核。</p>')
    add(f'<p>每批每协程 {p["config"]["batch"]:,} 条，{p["workers"]} 个工作协程。{len(seeds)} 个种子，各 {p["rounds"]} 轮。每项 {windows} 对计时窗口，计时系数 {p["scale"]}。</p>')
    choice=c.get('candidate','rows')
    ref={'guard':'perf/tero-row-guard','count':'perf/tero-row-count','rows':'perf/tero-eager-rows'}.get(choice,choice)
    if choice in patch_choices.versions:
        info='仅修改编码，对照组与实验组使用相同的解码器。解码倍率可用于检查测量波动。'
        if choice in patch_choices.review:
            info='该组合含五项存储修复。与 PR #8 比较时，计入所列改动的全部成本。'
        if choice in ('empty','combined','adaptive'):
            info+='只有从零容量开始追加才查找分组提示。非零容量适合检查回退。'
        if choice=='adaptive':
            info+='同一分组内，连续八次实际用量低于预估容量的 7/8 时，可降至近期峰值。大消息重新出现可能增加重试。'
        if choice in patch_choices.hint_keys:
            info+='容量提示只对追加接口起作用。先量长再写入可用作对照。'
        add('<p>'+patch_choices.labels[choice]+'。'+info+' 下方候选编号为 Git 树哈希。</p>')
    add(f'<p class="minor">基线 {h(c["heads"]["PR8"][:7])}　候选 {h(c["heads"][ref][:7])}　逻辑核 {h(p["cpu"])}　种子 {h(p["seeds"])}</p>')
    if c.get('targets','one')!='one':
        selection={'bytes':'按整包 4 KiB 分开','count':'按列表 32 项分开，找不到可用提示时回到第一目标'}[c['targets']]
        add(f'<p class="minor">调用侧使用双目标。仅对可复用的结构体列表，{selection}。两侧均含选择目标的开销，仍共用该类型的一个解码器。这个设置不延长已解码字符串或二进制的可用时间。</p>')
    if 'GOMEMLIMIT' in e:
        add(f'<p class="minor">GOGC {h(e["GOGC"])}　GOMAXPROCS {h(e["GOMAXPROCS"])}　GOMEMLIMIT {h(e["GOMEMLIMIT"])}</p>')
    add(f'<h2>输入构成</h2><p>各个种子合计 {n:,} 条，每条平均 {size/n:,.1f} B。每个种子只计一批，所有版本和复用策略共享同一批输入。重复计时不计入下表。</p>')
    def table(headings,lines):
        add('<div class="scroll"><table><thead><tr>'+''.join('<th>'+label+'</th>' for label in headings)+'</tr></thead><tbody>')
        for values in lines:add('<tr>'+''.join('<td>'+x+'</td>' for x in values)+'</tr>')
        add('</tbody></table></div>')
    for key in ('ByService','ByType'):
        def bar(x,style):
            return f'{x:.2f}%<i class="{style}"><span style="width:{x:.5f}%"></span></i>'
        if key=='ByType':add('<details><summary>按消息类型查看</summary>')
        else:add('<article>')
        table(['类型' if key=='ByType' else '服务','消息数','输入 B','消息占比','字节占比'],
              ([h(services.get(k,k)),f'{items:,}',f'{b:,}',bar(pc,''),bar(bc,'volume')] for k,items,b,pc,bc in cols[key]))
        add('</details>' if key=='ByType' else '</article>')
    add(f'<p class="minor">行分布 {h(c["geometry"])}，键名模式 {h(c["keys"])}，同类分块 {c["burst"]}，字段演进 {c["evolve"]}%。实际条数经整数配平。各行百分比独立四舍五入。</p>')
    if 'nested_flow' in cols:
        order={'original':'保持生成顺序','reverse':'逆序','shuffle':'随机重排'}[c['row_order']]
        count,larger,smaller,same=cols['nested_flow']
        add(f'<p class="minor">额外嵌套共 {count:,} 条，按服务和类型分别{order}。与上一条同组消息相比，原始对象的编码长度变大 {larger:,} 次，变小 {smaller:,} 次，持平 {same:,} 次。每批按循环计，其他类型位置保持不变。</p>')
    if 'order' in cols:
        limit=int(c["list_run"])
        label='保留生成顺序' if not limit else f'每轮按 {limit} 条长列表分组，若短列表不足则减少分组数'
        add('<h3>长短列表的相邻变化</h3>')
        add(f'<p class="minor">{label}。按同一个协程、同一类结构体指针列表观察，短列表 6–10 项，长列表 48–80 项。切换数包括每批最后一条到下批第一条。下表合计各输入种子和协程，各计一批。最后两列只看调用复用解码的子序列，跳过独立解码的消息。每个种子的记录和顺序校验值见 list-order.csv。</p>')
        def pattern(rows):
            for name,values in rows.items():
                def total(k):return sum(x[k] for x in values)
                def ratio(prefix):
                    n=total(prefix+'short')+total(prefix+'long')
                    t=total(prefix+'switches')
                    return f'{t:,} / {n:,}（{t/n:.1%}）' if n else '无列表'
                yield [h(name),f'{total("short"):,}',f'{total("long"):,}',ratio(''),f'{total("reused_short")+total("reused_long"):,}',ratio('reused_')]
        table(['策略','短列表','长列表','切换 / 全部列表','复用列表','切换 / 复用列表'],pattern(cols['order']))
    if 'schema' in c:
        view=c['schema']
        nested=sum(count for key,count,*_ in cols["ByService"] if key=="Nested")
        visible={'solo':0,'scalar':28,'init':28,'rpc':125}[view]
        description={'solo':'只识别行容器','scalar':'再读序号与标签','init':'再读序号与标签，执行默认初始化','rpc':'读取序号、标签和 Base，执行默认初始化'}[view]
        add(f'<p class="warn">解码目标 · {description}。{nested:,} 条嵌套消息各带 125 B 元数据，其中 {visible} B 会随对象写回。四种扩展模式使用相同输入字节，写回工作量可能不同。原始模式不加这批元数据。</p>')
    if 'fields' in cols:
        pad,mark,amount=cols['fields']
        position={'pad':'只追加大字段','front':'把小字段置于开头','tail':'把小字段置于末尾'}[c['unknown']]
        add(f'<p class="warn">额外嵌套压力测试 · {position}。{pad:,} 条带 16 KiB 大字段，{mark:,} 条带小字段，合计增加 {amount:,} B。与字段演进独立计数，可重叠。已知字段解码后重新编码不会写出这批未知字段。请按每秒请求数比较吞吐。</p>')
    if shares:
        add('<h2>如果只优化某类消息，整批能快多少？</h2>')
        add('<p>这是情景估算。逐条测量与吞吐计时分开，包含读钟、调度与 GC 波动。先在同一个种子内合计同类消息耗时，再取各个种子占比的中位数。各项中位数之和可能偏离 100%。</p>')
        add('<p class="minor">假定只加速表中这一类，其他消息的开销保持不变。若耗时占比为 f，局部提速 k 倍，整批倍率为 1 / (1 − f + f / k)。这不包含对缓存和 GC 的连带影响。表中采用第一种写入方式，所有版本的拆分见 leverage.csv，同一类中的具体类型见 costs.csv。</p>')
        sample=p['profiles'].split(',')[0]
        main=p['versions'].split(',')[0]
        rule=sample[len("Trial"):]
        name=h(labels.get(rule,'随机 '+rule[1:]+'%'))
        ordered=sorted((x for x in shares if (x['profile'],x['op'],x['version'])==(sample,'Reuse',main)),
                       key=lambda x:-x['time_pct'])
        top=ordered[0]
        if len(ordered)>1:
            add(f'<article>按 {name} 的完整解码抽样，PR #8 中耗时占比最大的一组是<b>{leverage.labels[top["family"]]}</b>。'
                f'占消息的 {top["message_pct"]:.1f}%，占耗时的 {top["time_pct"]:.1f}%。'
                f'若只让这一组快 10 倍，整批约为 <strong>{top["gain_10"]:.2f}×</strong>。</article>')
        for profile in p['profiles'].split(','):
            rule=profile[len("Trial"):]
            name=h(labels.get(rule,'随机 '+rule[1:]+'%'))
            for version in p['versions'].split(',')[:2]:
                add(f'<details><summary>{name}　{names[version]}</summary>')
                for op in ('Encode','Reuse','ReuseEdit'):
                    if op=='Encode' and profile!=sample:continue
                    group=[x for x in shares if (x['profile'],x['op'],x['version'])==(profile,op,version)]
                    group.sort(key=lambda x:-x['time_pct'])
                    add(f'<p><b>{operations[op]}</b></p>')
                    table(['消息类别','条数占比','输入字节占比','抽样耗时占比','各个种子范围','局部 2× 时整批','局部 10× 时整批'],
                         ([leverage.labels[x['family']],f'{x["message_pct"]:.1f}%',f'{x["byte_pct"]:.1f}%',
                           bar(x['time_pct'],'volume'),f'{x["min_pct"]:.1f}–{x["max_pct"]:.1f}%',
                           f'{x["gain_2"]:.2f}×',f'{x["gain_10"]:.2f}×'] for x in group))
                add('</details>')
    add('<h2>如何读表</h2><p>倍率为同一轮基线与候选墙钟耗时之比的中位数，超过 1 表示右侧更快。区间按配对中位数的顺序统计量计算。种子内的多轮共享输入，区间仅供参考。绝对值分别取各自的中位数。</p>')
    space='两侧均有足够大的输出缓冲。'
    if 'buffer' in c:
        nbytes=c['buffer']
        need(isinstance(nbytes,int) and nbytes>=0,'invalid scratch size')
        space=('每次从空缓冲开始。' if not nbytes else f'每个协程轮换八个 {nbytes:,} B 的输出缓冲，扩容后下轮仍从原容量开始。')+'两侧都保留最近八条输出，计时包含扩容与重试。'
    add('<p>'+space+'量长写入调用 EncodedSize 和 EncodeObject，追加调用 AppendObject。解码在返回前完成。若要让结果跨越下次解码或 Reset，请使用独立解码。复用路径要求目标由调用方独占，且每个工作协程持有自己的解码器。</p>')
    add('<p class="minor">零 GC 列统计没有触发自动回收的计时窗口，依次为左侧和右侧。解码时若集中在一侧，可以增大 --scale 再验证。无分配的编码通常不触发回收。“按先后拆分”列依次给出左侧先测、右侧先测时的倍率中位数。若相差较大，应检查计时长度和机器负载。</p>')
    for op,label in operations.items():
        add(f'<h2>{label}</h2>')
        for (action,a,b),rows in data.items():
            if op!=action:continue
            same=(a.startswith('append')==b.startswith('append'))
            kind='同调用方式，比较实现' if same else ('同一实现，比较调用' if a.endswith('8')==b.endswith('8') else '同时改变实现和调用')
            enabled=' open' if same else ''
            title_a=names[a] if op!='Reuse' else names[a].split(' · ')[0]
            title_b=names[b] if op!='Reuse' else names[b].split(' · ')[0]
            add(f'<details{enabled}><summary>{title_a} → {title_b}　<small>{kind}</small></summary>')
            changes=[];absolute=[];clusters=[]
            for r,zero,slot in rows:
                rule=r['strategy']
                tag=h(labels.get(rule,'随机 '+rule[1:]+'%'))
                fraction='—' if rule=='-' else f'{float(r["reuse_pct"]):.1f}% / {float(r["reuse_byte_pct"]):.1f}%'
                band='—' if not r['low'] else f'{float(r["low"]):.3f}–{float(r["high"]):.3f}'
                tone=''
                if r['low'] and not smoke and not r['uncovered'] and slot*2==windows:
                    tone='good' if float(r['low'])>1 else ('slow' if float(r['high'])<1 else '')
                if 'cluster' in r:
                    q=r['cluster']
                    if r['repeated_input'] or q['lo']<=1<=q['hi']:tone=''
                    clusters.append([tag, f'{q["wall"]:.3f}×',f'{q["lo"]:.3f}–{q["hi"]:.3f}',
                                     f'{q["min_gain"]:.3f}–{q["max_gain"]:.3f}',f'{q["faster"]} / {q["seeds"]}',
                                     f'{q["cpu"]:.3f}×',f'{q["full"]:.3f}×'])
                order=' / '.join('—' if r[k] is None else f"{r[k]:.3f}×" for k in ('left_first','right_first'))
                changes.append([tag,fraction,f'<b class="{tone}">{float(r["gain"]):.3f}×</b>',band,
                                f'{int(r["wins"])} / {windows}',f'{int(r["seed_wins"])} / {len(seeds)}',
                                f'{slot} / {windows}',order,f'{zero[0]} → {zero[1]}'])
                def pair(s,d=1):
                    return ' → '.join(format(float(r[a+'_'+s]),',.'+str(d)+'f') for a in ['base','candidate'])
                absolute.append([tag,pair('msg_s',0),pair('ns'),pair('B'),pair('allocs',2)])
            table(['策略','复用条数 / 字节占比','倍率','配对区间','胜出轮次','胜出种子','左侧先测','按先后拆分','零 GC 窗口'],changes)
            if not smoke and any(r['uncovered'] for r,_,_ in rows):
                add('<p class="warn">部分解码对照中，至少一侧有 50% 或更多的窗口未触发自动 GC。请先增大 --scale 验证长期吞吐。相关行不标注快慢颜色。</p>')
            if clusters:
                add('<p class="minor">每个种子只计一个中位数。区间假设各批独立，未对多次比较校正。可用 by-seed.csv 和 seed-summary.csv 复核。</p>')
                if any(q.get('repeated_input') for q,_,_ in rows):
                    add('<p class="warn">不同种子生成了相同的消息序列，独立性假设可能不成立。</p>')
                table(['策略','按种子汇总','种子区间','最慢至最快','胜出批次','CPU 比','含批后 GC 的 CPU 比'],clusters)
            add('<p class="minor">每条消息的实际开销</p>')
            table(['策略','条/秒','纳秒','分配 B','分配次数'],absolute)
            if any(slot*2!=windows for _,_,slot in rows):add('<p class="warn">顺序没有完全配平。两版本可用偶数对，四版本建议使用 24 的倍数。</p>')
            add('</details>')
    add('<footer>仅含合成输入。编码仅展示一次，各策略的重复对照见 gains.csv。可在 comparison.csv 查看各行数值，在 workload.csv 查看分种子的分布。未计网络、业务逻辑和排队。</footer></main></body></html>')
    return '\n'.join(document)+'\n'

def generate(folder):
    target=folder/'result.html'
    target.write_text(html(folder),encoding='utf-8')
    return target

if __name__=='__main__':
    import sys
    print(generate(Path(sys.argv[1])))

