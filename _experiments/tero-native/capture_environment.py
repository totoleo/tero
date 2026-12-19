"""Record only relevant build and machine settings. No arbitrary environment or host identifiers."""
from pathlib import Path
import json, os, platform, subprocess, sys

here=Path(__file__).resolve().parent

def read(path):
    p=Path(path)
    return p.read_text().strip() if p.is_file() else None

def command(*cmd):
    return subprocess.check_output(cmd,cwd=here,env=dict(os.environ,GOTOOLCHAIN='local'),text=True).strip()

def info():
    tools=[]
    for go in sys.argv[1:] or ['go']:
        env=json.loads(command(go,'env','-json','GOVERSION','GOOS','GOARCH','GOAMD64','CGO_ENABLED','GOEXPERIMENT'))
        tools.append(env)
    config=dict(
        recorded_utc=command('date','-u','+%FT%TZ'),
        kernel=platform.release(),architecture=platform.machine(),system=platform.system(),
        cpu=next((line.split(':',1)[1].strip() for line in (read('/proc/cpuinfo') or '').splitlines() if line.startswith('model name')),None),
        affinity=sorted(os.sched_getaffinity(0)),
        cpu_max=read('/sys/fs/cgroup/cpu.max'),cpuset=read('/sys/fs/cgroup/cpuset.cpus.effective'),
        memory_max=read('/sys/fs/cgroup/memory.max'),
        git=command('git','--version'),python=platform.python_version(),node=command('node','--version'),
        go=tools,
        git_refs={**json.loads((here/'heads.json').read_text()), **json.loads((here/'guard-head.json').read_text()),
                  **json.loads((here/'count-head.json').read_text()), **json.loads((here/'cleanup-head.json').read_text()),
                  **{k:v for k,v in json.loads((here/'decay-head.json').read_text()).items() if k.startswith('perf/')},
                  **{k:v for k,v in json.loads((here/'empty-head.json').read_text()).items() if k.startswith('perf/')} },
        measurement=dict(
            mode='Linux JIT. Standard toolchain unless sources/index.json explicitly labels the variant as an overlay.',
            GOGC=100,GOMAXPROCS='per plan workers', GOMEMLIMIT=os.environ.get('GOMEMLIMIT','default'),
            affinity='per plan cpu, one timed process at a time',
            elapsed='Wall time per completed operation. Automatic GC included. Setup, warm-up and explicit collections outside timing.',
            checks='Recomputed input composition, per-version digests, completed bytes and scheduling order.',
            stats='Median of within-round ratios. Intervals use binomial order statistics under independence. Repeated seeds share a process.',
            scope='Synthetic messages, eager decode and application edits. No network, queueing or online service captures.'),
        notes=[
            'accept127 partially overlapped build preflight for seed 3947. Prefer clean127.',
            'fastcopy had build overlap during exploratory measurement. Prefer prefix and distribution.',
            'Historical test harnesses differ only in BenchmarkSyntheticMix registration among named active Go sources. TestSyntheticLab drives the recorded measurements directly. See raw/source-check.log.',
            'horizon, horizon127, controls/replicas, controls/stages, cpu and example use identical compiled harnesses per comparison after registration alignment.',
            'Synthetic keys, container sizes and service weights are controlled input assumptions. No claims of production prevalence.',
            'The automatic collector may not run in short windows. Compare raw/stability.csv and raw/{horizon,horizon127}/summary.csv.',
            'The host restarted during compatibility checks around 2026-12-18 04:33 UTC. No timed window crosses this restart. Settings above are post-restart. Saved measurements belong to separate experiments.',
            'The running session was interrupted around 2026-12-19 00:06 UTC with nine full batches of controls/stages complete. Plus20-3727 was run again from its start. Each rebuilt binary had identical .text, .data, .noptrdata and .rodata. The Go PC tables matched after normalizing temporary paths. See raw/controls/stages/resume-sections.json.',
            'A second interruption at 02:31 UTC affected Plus20Even-102847 under Go 1.27.5. This batch was fully restarted after five completed batches. See raw/replication/go127/resume-sections.json for the matching code sections.',
            'Interrupted batches were excluded in full. Completion reran each affected profile and seed with the original program order. See interrupted below.',
            'The revised branch and both partial variants have ordinary Go implementations. Only the decoder code in internal/jit/codec changed relative to PR #8. See raw/guard-verify.log.',
            'An optional follow-up reduces stale predictions after eight consecutive smaller writes. See raw/decay-review.log.',
            'The isolated append change is a separate branch with a PR #8 parent. It adds no runtime hooks. See raw/empty-review.log and empty-head.json.',
            'shared/go* measures two independent goroutines pinned together to logical CPUs 1 and 2. Each uses its own outputs and 1,600 messages, with shared encoding metadata. It is a codec benchmark and contains no network calls.',
            'The 15 archetype fixtures use the original benchmark, fixture and contract files from PR #8. The benchmark allocates enough capacity before the append timer starts.',
            'The resumed compatibility matrix used GOMEMLIMIT=3000MiB for build resources. This change did not apply to timed measurements.',
            'The Go race build selects the reflection backend. Emulated and cross-compiled builds are compatibility checks only.'],
        interrupted=[str(p.relative_to(here)) for p in sorted((here/'raw').rglob('*.interrupted*'))])
    return config

if __name__=='__main__':print(json.dumps(info(),indent=2))
