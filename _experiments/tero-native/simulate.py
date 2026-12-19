#!/usr/bin/env python3
"""只用权重和种子生成消息，对比 PR #8 与本地候选。无需任何服务数据。"""
import argparse
import csv
import hashlib
import json
import math
import os
from pathlib import Path
import subprocess
import shutil
import sys
import tempfile

from summary import read, need, write
import field_noise
import schema_views
import patch_choices

LAB = Path(__file__).resolve().parent
SERVICES = ("Gateway", "Feed", "Batch", "Nested")
SHAPES = ("ShortI32", "GroupedMaps", "TenLists")
RULES = {"OnlyNested", "OnlyGroups", "EscapeNested"}


def weights(spec, names):
    values = [int(x) for x in spec.split(",")]
    if len(values) != len(names) or min(values) < 0 or max(values) > 1_000_000 or sum(values) == 0:
        raise ValueError("权重应为 " + "、".join(names) + " 对应的非负整数，至少一项为正，单项不超过 1000000")
    return {name: n for name, n in zip(names, values) if n}


def modes(spec):
    result = []
    for item in spec.split(","):
        item = item.strip()
        if item in RULES:
            code = item
        elif item.isdecimal() and 0 <= int(item) <= 100:
            code = "R" + str(int(item))
        else:
            raise ValueError("复用策略应为 0 到 100 的整数或 OnlyNested、OnlyGroups、EscapeNested")
        if code in result:
            raise ValueError("复用策略重复")
        result.append(code)
    return result


def make_config(a):
    base = json.loads((LAB/"bench/binding.json").read_text())
    services = {k: base["services"][k] for k in SERVICES}
    services["Nested"] = weights(a.shapes, SHAPES)
    profile = dict(weights=weights(a.weights, SERVICES), keys=a.keys,
                   burst=a.burst, evolve=a.evolve, spread_attrs=a.spread)
    if getattr(a,"row_order",None) is not None:
        profile["row_order"]=a.row_order
    if getattr(a,"list_run",None) is not None:
        profile["list_run"]=a.list_run
    if getattr(a,"schema","plain")!="plain":
        profile["view"]=a.schema
    if getattr(a,"unknown","none")!="none":
        profile["unknown"]=a.unknown
    if a.geometry != "fixed":
        profile["geometry"] = a.geometry
    return dict(batch=a.batch, services=services,
                profiles={"Trial"+rule: profile.copy() for rule in modes(a.reuse)})


def verify(out, destination=None, quiet=False):
    plan, data = read(out)
    rows = []
    composition = []
    with (out/"stats.csv").open() as f:
        stats = {(r["profile"],r["op"],r["version"]):r for r in csv.DictReader(f)}
    reference = next(iter(data))
    versions = plan["versions"].split(",")
    with (out/"gains.csv").open() as f:
        gains = list(csv.DictReader(f))
    for profile, sessions in data.items():
        rule = profile[len("Trial"):]
        count = size = loan = loan_bytes = 0
        for seed, (meta, _, _) in sessions.items():
            info = meta["info"]
            need(info["Digests"] == data[reference][seed][0]["info"]["Digests"], (profile, seed))
            n = info["Count"]
            mode=plan["config"]["profiles"][profile].get("unknown","none")
            if mode!="none":
                amounts=field_noise.amounts({k:c[0]//plan["workers"] for k,c in info["ByType"].items()},
                                             mode,plan["workers"])
                need(tuple(info[k] for k in ("PaddedFrames","MarkedFrames","ExtraBytes"))==amounts,
                     (profile,seed,"injected bytes"))
            groups = sum(info["ByType"].get(k, [0])[0] for k in SHAPES[1:])
            nested = info["ByService"].get("Nested", [0])[0]
            if rule in RULES:
                expected = {"OnlyNested": nested, "EscapeNested": n-nested, "OnlyGroups": groups}[rule]
            else:
                expected = (plan["config"]["batch"]*int(rule[1:])//100)*plan["workers"]
            need(info["Loan"] == expected == sum(info["LoanKinds"].values()), (profile, seed, expected))
            need(len(info["LoanHash"]) == plan["workers"] and 0 <= info["LoanBytes"] <= info["Input"], profile)
            count += n
            loan += expected
            size += info["Input"]
            loan_bytes += info["LoanBytes"]
            if profile == reference:
                for group in ("ByType", "ByService"):
                    for label, (messages, amount) in sorted(info[group].items()):
                        composition.append(dict(seed=seed,group=group,name=label,messages=messages,input_B=amount,
                                                message_pct=100*messages/n, byte_pct=100*amount/info["Input"]))
        for gain in gains:
            if gain["profile"] != profile:
                continue
            op, base, new = gain["op"], gain["base"], gain["candidate"]
            # Every profile uses the same wire bytes. A writer never takes a
            # loan. Show it once and keep all replicate controls in gains.csv.
            if op == "Encode" and profile != reference:
                continue
            if len(plan["versions"].split(",")) == 4:
                if op == "Reuse" and (base, new) != tuple(versions[:2]):
                    continue
                if (base, new) == tuple(versions[1:3]):
                    continue
            old, current = stats[(profile,op,base)], stats[(profile,op,new)]
            rows.append(dict(strategy=rule if op != "Encode" else "-", operation=op, base=base,candidate=new,
                             reuse_pct=round(100*loan/count,4) if op!="Encode" else "",
                             reuse_byte_pct=round(100*loan_bytes/size,4) if op!="Encode" else "",
                             gain=float(gain["wall_gain"]), low=gain["wall_low"], high=gain["wall_high"],
                             wins=gain["wall_wins"], pairs=gain["pairs"], seed_wins=gain["wall_seed_wins"],
                             base_msg_s=old["msg_s"], candidate_msg_s=current["msg_s"],
                             base_ns=old["wall_ns"], candidate_ns=current["wall_ns"],
                             base_B=old["B"], candidate_B=current["B"],
                             base_allocs=old["allocs"], candidate_allocs=current["allocs"]))
    pairs = 5 if len(plan["versions"].split(","))==4 else 1
    need(len(rows)==len(data)*(1+pairs)+pairs,"缺少测量")
    destination = destination or out
    if "list_run" in plan["config"]["profiles"][reference]:
        import list_series
        write(destination/"list-order.csv",list_series.verify(plan,data))
    if "row_order" in plan["config"]["profiles"][reference]:
        import row_permutation
        write(destination/"row-order.csv",row_permutation.verify(plan,data))
    write(destination/"workload.csv", composition)
    write(destination/"comparison.csv", rows)
    if len(data[reference])>=6:
        from seed_rates import calculate
        for tag,values in calculate(plan,data).items():
            write(destination/(tag+'.csv'),values)
    from leverage import estimate
    write(destination/"leverage.csv",estimate(plan,data))
    if quiet:
        return
    print("策略 / 操作 / 基线 → 候选 / 复用条数与字节占比 / 配对吞吐倍率 / 胜出轮次")
    for r in rows:
        op = {"Encode":"编码","Reuse":"解码","ReuseEdit":"读改写"}[r["operation"]]
        share = "—" if r["strategy"]=="-" else f'{r["reuse_pct"]:.2f}% / {r["reuse_byte_pct"]:.2f}%'
        print(f'{r["strategy"]:13s} {op}  {r["base"]} → {r["candidate"]}  {share}   '
              f'{r["gain"]:.3f}×  {r["wins"]}/{r["pairs"]}')


def measurement_key(options, environment, sources):
    payload = json.dumps([options,environment,sources],sort_keys=True,separators=(',',':'))
    return hashlib.sha256(payload.encode()).hexdigest()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("output", type=Path, help="新的结果目录")
    p.add_argument("--weights", default="48,24,8,20", help="网关、列表、批处理、额外嵌套的相对条数")
    p.add_argument("--shapes", default="60,20,20", help="嵌套中 i32 短列表、分组 Map、十层列表的相对条数")
    p.add_argument("--reuse", default="0,50,100,OnlyNested,OnlyGroups",
                   help="复用百分比或 OnlyNested、OnlyGroups、EscapeNested，逗号分隔")
    p.add_argument("--targets",choices=["one","bytes","count"],default="one",
                   help="复用结构体列表时，用单一目标，或以 4 KiB 包长、32 个列表元素为界分成两个目标")
    p.add_argument("--candidate", choices=["rows","guard","count",*patch_choices.versions], default="rows",
                   help="与 PR #8 比较。rows 复用旧行，guard 按包长控制，count 按实际行数限制回收。独立编码实验有 width 外层容量提示、deep 分叉处容量提示、empty 只在零容量时预测、adaptive 在 empty 基础上连续八次明显用不满后下调、payload 列表写入。ready 为五项修复，guarded、counted 叠加对应解码改动，combined 再给 guarded 加上 empty")
    p.add_argument("--schema", choices=("plain",*schema_views.views),default="plain",
                   help="额外嵌套的目标类型。plain 原样，solo 忽略新增字段，scalar 读取业务字段，init 加默认值初始化，rpc 还读取 Base")
    p.add_argument("--buffer", default="hot", help="输出缓冲。hot 为足量，0 为空，正整数为每个槽位的字节数，固定轮换 8 个槽位")
    p.add_argument("--writer", choices=["sized","append","both"],
                   help="量长后写入、单次追加，或两种都测。width、deep、empty、adaptive 和 combined 默认追加，其他默认量长后写入")
    p.add_argument("--geometry", choices=["fixed","even","varied","wide","skew"], default="fixed", help="三种嵌套类型的尺寸分布。完整的 16 条同类消息在后四档保持相同总字节数")
    p.add_argument("--keys", choices=["mixed","stable","alternate","phase","churn"], default="mixed")
    p.add_argument("--spread", action="store_true", help="在消息内打散属性表的键数")
    p.add_argument("--batch", type=int, default=1000, help="每批消息数，1 到 20000")
    p.add_argument("--evolve", type=int, default=0, help="插入未知字段及重排字段的消息百分比")
    p.add_argument("--unknown", choices=field_noise.MODES, default="none",
                   help="额外嵌套隔条加 16 KiB 未知字段。pad 仅填充，tail 或 front 再给每条加一个末尾或前置字段")
    p.add_argument("--burst", type=int, default=1, help="同类消息分块大小")
    p.add_argument("--row-order",choices=["original","reverse","shuffle"],
                   help="按服务和类型分组，只在额外嵌套消息所在的位置保留原序、反向或随机排列")
    p.add_argument("--list-run",type=int,help="记录长短列表切换次数。0 保持顺序，1 至 20000 设置每组长列表的目标条数，仅在已有列表的位置上重排")
    p.add_argument("--seeds", default="4201,6301,3457,9173")
    p.add_argument("--rounds", type=int, default=6)
    p.add_argument("--scale", type=float, default=1.2, help="扩大计时窗口，例如 16 覆盖更多 GC 周期")
    p.add_argument("--workers", type=int, default=1)
    p.add_argument("--cpu", help="指定 Linux 逻辑核，如 1,2")
    p.add_argument("--smoke", action="store_true", help="只验证首次运行与输入，不作性能结论")
    p.add_argument("--config-only", action="store_true", help="只导出合成配置，不编译")
    p.add_argument("--resume", action="store_true", help="沿用原参数继续未完成的整批测试")
    a = p.parse_args()
    patched=a.candidate in patch_choices.versions
    if a.writer is None:a.writer="append" if a.candidate in patch_choices.hint_keys else "sized"
    if a.candidate in patch_choices.hint_keys and a.writer=="sized":
        print("仅测量长写入不会调用新增容量判断。测追加可选 --writer append 或 --writer both。",file=sys.stderr)
    if a.candidate in ("empty","adaptive","combined") and a.buffer!="0" and a.writer!="sized":
        print("当前输出缓冲已有容量。观察零容量提示带来的收益请选择 --buffer 0。",file=sys.stderr)
    if a.list_run is not None and not 0<=a.list_run<=20000:
        p.error("列表分组长度应为 0 至 20000，0 表示只记录原有顺序")
    if a.buffer!="hot":
        if not a.buffer.isascii() or not a.buffer.isdigit() or len(a.buffer)>19 or int(a.buffer)>sys.maxsize//8:
            p.error("输出缓冲须为 hot、0 或八个槽位能容纳的正整数字节数")
        a.buffer=int(a.buffer)
    if not math.isfinite(a.scale) or a.scale <= 0:
        p.error("计时系数必须为正的有限数值")
    if a.resume:
        if a.config_only or not (a.output/"plan.json").is_file():
            p.error("续跑需要原来的计时目录及 plan.json")
        if (a.output/"result.html").exists():
            p.error("该目录已有完整报告，重新测量请使用新目录")
    elif a.output.exists():
        p.error("请指定尚不存在的结果目录。如要继续中断的测试，请加 --resume")
    if not 1 <= a.batch <= 20000 or not 1 <= a.burst <= a.batch or not 0 <= a.evolve <= 100:
        p.error("批量、分块大小或演进比例超出范围")
    try:
        cfg = make_config(a)
        seeds = [int(x) for x in a.seeds.split(",")]
    except ValueError as ex:
        p.error(str(ex))
    if len(set(seeds)) != len(seeds) or min(seeds) < 1 or max(seeds) > 2**62 or a.rounds < 1 or a.workers < 1:
        p.error("种子应为不重复的正整数，轮数和工作协程数必须为正")
    out = a.output.resolve()
    if a.config_only:
        out.mkdir(parents=True)
        (out/"config.json").write_text(json.dumps(cfg, indent=2)+"\n")
        print(out/"config.json")
        return
    if not hasattr(os, "sched_getaffinity"):
        p.error("测量需要支持 taskset 的 Linux")
    cpus = sorted(os.sched_getaffinity(0))
    if a.workers > len(cpus):
        p.error("可用逻辑核不足")
    cpu = a.cpu or ",".join(map(str,cpus[:a.workers]))
    try:
        chosen = [int(x) for x in cpu.split(",")]
    except ValueError:
        p.error("逻辑核用逗号分隔")
    if len(chosen) != a.workers or len(set(chosen)) != a.workers or not set(chosen).issubset(cpus):
        p.error("每个工作协程请指定一个不同且可用的逻辑核")
    with tempfile.TemporaryDirectory(prefix="tero-sim-") as tmp:
        for key in ("GOFLAGS","TERO_SIMLAB","TERO_MIX_PROFILES","TERO_MIX_SEED","TERO_MIX_CONFIG","TERO_SIM_WORKERS"):
            os.environ.pop(key, None)
        os.environ.update(D=tmp, FRUGAL_NO_JIT="0", FRUGAL_CONTRACT_BACKEND="jit", GOTOOLCHAIN="local")
        from policy import patch
        from create import build, d
        from append_lab import patch as append_writer
        name,writer = {"rows":("accepted","appendAccepted"), "guard":("revised","appendRevised"),
                       "count":("countRows","appendCount"),**patch_choices.versions}[a.candidate]
        original = ["release8", name]
        append = ["append8", writer]
        versions = {"sized":original,"append":append,"both":original+append}[a.writer]
        def call(*args):
            subprocess.run([sys.executable,"-B",*args],check=True)
        call(LAB/"rebuild.py","--sources","release8","accepted")
        from snapshot import digest, files
        from harness import inputs, align
        align(d)
        if patched:
            patch_choices.install(d,a.candidate)
        elif a.candidate != "rows":
            (d/"accepted").rename(d/name)
            subprocess.run(["git","apply","--whitespace=error",LAB/f"row-{a.candidate}.patch"],cwd=d/name,check=True)
        def code(tree):
            return digest({k:x for k,x in tree.items() if not k.startswith(("tests/", "docs/"))})
        baseline={v:code(files(d/v)) for v in original}
        if not patched and a.candidate != "rows":
            proof=json.loads((LAB/f"{a.candidate}-proof.json").read_text())
            for alias,digest_value in baseline.items():
                need(proof[alias]["library"]==digest_value, (alias,"source identity"))
        identities={}
        if a.writer != "sized":
            for src,v in zip(original,append):
                shutil.copytree(d/src,d/v)
        (d/"bin").mkdir()
        for v in versions:
            if a.geometry != "fixed":
                subprocess.run(["git","apply","--whitespace=error",LAB/"geometry.patch"],cwd=d/v,check=True)
            patch(d/v, trial=True)
            if a.unknown!="none":field_noise.install(d/v)
            if a.schema!="plain":schema_views.install(d/v)
            if a.list_run is not None:
                import list_series
                list_series.install(d/v)
            if a.row_order is not None:
                import row_permutation
                row_permutation.install(d/v)
            if a.targets!="one":
                import list_targets
                list_targets.install(d/v,a.targets)
            if a.buffer!="hot":
                import buffers
                buffers.patch(d/v,a.buffer,v in append)
            elif v in append:
                append_writer(d/v)
            tree=files(d/v)
            source=original[append.index(v)] if v in append else v
            need(code(tree)==baseline[source], (v,"unexpected library change"))
            bench=digest(inputs(tree))
            identities[v]=dict(snapshot=source,library=code(tree),harness=bench,source_sha256=digest(tree))
            build(v)
            if a.list_run is not None:
                need("--- PASS: TestSyntheticListSeries " in (d/(v+"-check.log")).read_text(),(v,"list order"))
            if a.row_order is not None:
                need("--- PASS: TestSyntheticRowPermutation " in (d/(v+"-check.log")).read_text(),(v,"nested order"))
            if a.buffer!="hot":
                need("--- PASS: TestSyntheticOutputBuffers " in (d/(v+"-check.log")).read_text(),(v,"output lifetime"))
        for x,y in zip(versions[::2],versions[1::2]):
            need(identities[x]["harness"]==identities[y]["harness"], (x,y,"different test sources"))
        config=d/"trial.json"
        config.write_text(json.dumps(cfg,indent=2)+"\n")
        os.environ["TERO_MIX_CONFIG"]=str(config)
        options = {k:v for k,v in vars(a).items() if k not in ("output","resume")}
        if a.unknown=="none":options.pop("unknown")  # Keep earlier default-run resume identities.
        if a.list_run is None:options.pop("list_run")
        if a.row_order is None:options.pop("row_order")
        if a.targets=="one":options.pop("targets")
        if a.buffer=="hot":options.pop("buffer")
        if a.schema=="plain":options.pop("schema")
        options.update(cpu=cpu,aliases=versions,heads=json.loads((LAB/"heads.json").read_text()))
        if patched:
            options['heads'][name]=patch_choices.ids(name)[1]['tree']
            patch_choices.verify(name,options['heads'],identities)
        elif a.candidate != "rows":
            options['heads'].update(json.loads((LAB/f"{a.candidate}-head.json").read_text()))
        env=json.loads(subprocess.check_output(["go","env","-json","GOVERSION","GOOS","GOARCH","GOAMD64","CGO_ENABLED","GOEXPERIMENT"]))
        env.update(GOGC="100",GOMAXPROCS=str(a.workers),GOMEMLIMIT=os.getenv("GOMEMLIMIT","default"),
                   runner_sha256=hashlib.sha256((LAB/"run.py").read_bytes()).hexdigest())
        identity=measurement_key(options,env,identities)
        if a.resume:
            saved=json.loads((out/"plan.json").read_text())
            if saved.get("identity")!=identity or saved["config"]!=cfg:
                p.error("计时参数、生成配方、源码或编译环境与原记录不符，请在新目录测量")
        call(LAB/"run.py","--identity",identity,*(["--resume"] if a.resume else []),"--cpu",cpu,"--workers",str(a.workers),"--out",out,"--versions",",".join(versions),
             "--profiles",",".join(cfg["profiles"]),"--ops","Encode,Reuse,ReuseEdit",
             "--seeds",str(seeds[0]) if a.smoke else ",".join(map(str,seeds)),
             "--rounds","2" if a.smoke else str(a.rounds),"--tail","0" if a.smoke or a.workers>1 else "4",
             "--scale","0.2" if a.smoke else str(a.scale))
        call(LAB/"summary.py",out)
        verify(out)
        (out/"config.json").write_bytes(config.read_bytes())
        (out/"identities.json").write_text(json.dumps(identities,indent=2)+"\n")
        (out/"experiment.json").write_text(json.dumps(options,indent=2)+"\n")
        (out/"environment.json").write_text(json.dumps(env,indent=2)+"\n")
        from client_report import generate
        print(out/"comparison.csv")
        print(generate(out))
        if a.smoke:
            print("本次只验证了构建和输入一致性，短测倍率不足以判断性能。")


if __name__ == "__main__":
    main()
