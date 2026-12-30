# 用合成负载比较完整编解码

这组基准在本地构造 Thrift Binary 对象。它复用了 `BenchmarkArchetypes` 的 15 种类型或大小组合，并增加三种嵌套容器。所有比例都是可以证伪的测试假设。运行时只需仓库、测试依赖和一份可选的权重配置。无需录制、读取或上传服务流量。

## 快速运行

在仓库根目录执行下列命令。显式列出文件可以隔离 `tests/frugal_test.go` 初始化时启动的连续强制 GC 循环。常规自动 GC 仍开启。原有压力测试可用单独的 `go test ./...` 运行。

```sh
cd tests
FRUGAL_NO_JIT=0 FRUGAL_CONTRACT_BACKEND=jit GOMAXPROCS=1 \
  TERO_MIX_PROFILES=Fleet,Plus5 TERO_MIX_SEED=7301 \
  go test -mod=readonly -count=1 -run '^Test(APIContract_Backend|Synthetic)' \
  -bench '^BenchmarkSynthetic(Mix|RPC)$' -benchmem -benchtime=300ms \
  archetypes_test.go api_contract_test.go synthetic_*test.go
```

JIT 探针检查本进程是否首次编译了一个独立类型。需要重复时在 shell 外层循环运行多次命令，每次使用新进程。仅运行反射路径时设 `FRUGAL_NO_JIT=1 FRUGAL_CONTRACT_BACKEND=reflect`。

一次 Go benchmark 迭代恰好遍历一批消息。比较时优先看 `ns/msg`、`messages/s` 或 `ns/rpc`、`rpc/s`。默认 `ns/op`、`B/op`、`allocs/op` 表示整批，折算到单条时要除以批量大小。MB/s 使用每次实际读写的字节数。

| 路径 | 每条计入的工作 |
|---|---|
| Mix / Encode | 调用 `EncodedSize` 后用 `EncodeObject` 写入可复用的连续缓冲区 |
| Mix / Decode | 创建新对象，`DecodeObject` 完整解码，保留最近 8 个结果（默认批量） |
| Mix / Reuse | 每种 Go 类型使用独立的 `ReusableDecoder` 和目的对象，单独报告 |
| Mix / EditWrite | 完整普通解码，按类型读取和更改字段，部分追加元素或键，再量长和写出 |
| Mix / ReuseEdit | 使用和 Reuse 相同的解码器与目标，完整解码，执行和 EditWrite 相同的修改，再量长和写出。下一条消息复用上次改过的对象 |
| RPC / Server | 解码一个独立生成的 `SmallRPCEnvelope` 请求，再量长和写出一条混合响应 |
| RPC / Client | 量长和写出同分布的小请求，再完整解码一条混合响应 |

RPC 两个方向分别计时。请求和响应按索引配对，内容彼此独立。不含网络、协议外层消息头、业务计算和排队。普通解码没有推迟到访问时的工作。

## 负载假设

[默认配置](../tests/synthetic_mix.json) 每批 1,000 条，先按服务权重分配，再按各服务的类型权重分配。两层都按消息条数用最大余数法分配，余数相同时按名称排序。字节占比和耗时占比需要另行测量。每个种子固定同一服务和类型的生成序列，长度、字段缺失、字符串内容和键的变化方式随样本变化。

| 配置 | 目的 |
|---|---|
| Gateway、Feed、Batch | 单测以小请求、结构体列表、批处理为主的三种服务 |
| Fleet | 三个服务按 60%、30%、10% 组合，默认全部 15 种都出现 |
| Burst | 与 Fleet 同一批消息，按服务和类型形成最长 16 条的块，再打乱块顺序。相邻同类块可能连起来 |
| Evolved | 与 Fleet 相同的对象和顺序。随机 20% 在输入前加 7 字节的未知 i32 字段，有多个已知字段时把首字段移至末尾。写回时忽略新增字段 |
| Plus1、Plus5、Plus20 | 用嵌套压力样本替换 1%、5%、20% 的消息。剩余三类服务仍按 6:3:1 分配 |
| VariedFleet、VariedPlus5、VariedPlus20 | 调整普通结构体列表中属性表的键数，对应Fleet、Plus5、Plus20，每条输入字节数保持不变 |
| Nested | 60% ShortI32、20% GroupedMaps、20% TenLists |
| Stable、Alternating、Phases、Churn | GroupedMaps 和 TenLists 各半，分别固定短键、按生成索引交替两组键、每 16 个索引换键、每个索引换键 |

- ShortI32 为 64 个 i32 键的 Map，每键 1 至 3 个结构体指针，数量分布为 1:2:1。GroupedMaps 为 64 个 i32 键，每键只有一张双键字符串表，放在一个列表里。TenLists 为十层列表，含 64 张同类表。普通 Go Map 遍历顺序无保证，GroupedMaps 生成时的交替或分段不能保证写出时也按那个顺序。
- 未指定 `keys` 时，每种服务和类型内按 10 条循环，前 5 条固定，接下来依次为 2 条交替、2 条分段、1 条逐项换键。样本不足时取前缀。例如 Plus1 中的 4 条双键表压力消息都使用固定键。这一点会影响跨占比的比较。
- 短列表和长列表中心长度分别为 8 和 64，长度在上下 25% 内变化。列表每个元素的标题、标签和属性表独立地以 10% 概率缺失。测试的二进制块中心为 4 KiB。
- 可选 `spread_attrs` 会在每条普通结构体列表消息内重新分配已有的属性键值对，保持每项有无属性表、总条目数和二进制总长度。每 20 张非空指针的表分为 2 张空表、8 张单键表、6 张双键表、2 张三键表、1 张四键表和 1 张十键表，尾组按较小的组合补足。此选项会改变测试值和部分键名，不会更改编解码器。嵌套压力样本保持原状。

## 改用自己的比例

用 `TERO_MIX_CONFIG` 指向本地 JSON 文件，用 `TERO_MIX_PROFILES` 选择逗号分隔的配置名，省略则依次跑文件中所有配置。使用正整数相对权重，删除不需要的项。批量范围为 1 到 20,000，单项最大权重为 1,000,000。大批量的对象和输入都会留在堆中，比较时应保持相同的批量、种子和 GC 设置。

```json
{
  "batch": 1000,
  "services": {
    "Short": {"SmallRPCEnvelope": 9, "UnionLike": 1},
    "Long": {"ListOfPtrStructs_64": 3, "ShortI32": 1}
  },
  "profiles": {
    "Trial": {"weights": {"Short": 80, "Long": 20}, "burst": 4, "evolve": 10, "keys": "mixed"}
  }
}
```

上例会生成 720 条小对象、80 条 UnionLike、150 条长列表和 50 条 ShortI32。RPC 基准将这一比例用于响应。请求固定为小对象。

## 比较的有效性

生成、预热与校验在计时之外。先用仓库反射实现产生参考字节，递归规范化生成数据中 Map 的条目顺序，再用固定种子旋转起点。计时中的编码仍遍历普通 Go Map。每条都检查普通解码、复用解码、消费长度、覆盖输入后的结果、写入边界、反射互读，以及编辑后的重新编码。按逻辑值比较 Map。任何一条失败会使整批失败。此检查不能代替现有的 Apache Thrift 互通、截断输入和异常路径测试。

PR #6 的 `22a872f` 对部分合法的 `map<i32,list<struct>>` 输入会报错。含 ShortI32 的配方应从能读完整批次的 `52ad3ff` 起比较。不要丢弃失败消息或用提前返回的耗时计算加速比。

## 在总字节数相同时改变深层容器的分布

在某个 profile 设置 `"geometry":"varied"`，也可选 `even`、`wide` 和 `skew`。省略或使用 `fixed` 保留原始样本。额外的四档只作用于 `ShortI32`、`GroupedMaps` 和 `TenLists`，按同一服务、同一种消息、同一种子配对。每个组合的消息数取 16 的倍数，避免最后一个不完整的块改变总工作量。

| 档位 | 每条外层行数 | 每行数量 | 每张内层 Map 的键数 |
|---|---|---|---|
| even | 32 | 两张表或四个结构体 | 2 |
| varied | 2 至 106 | 0 至 6 张表或 0 至 10 个结构体 | 0 至 8 |
| wide | 2 至 320 | 与 varied 相同 | 0 至 8 |
| skew | 2 至 320 | 与 wide 相同 | 每 64 张表有一张含 65 项 |

每 16 条消息都有 512 行。短列表共含 2,048 个结构体。另两种消息各含 1,024 张表、2,048 个键值对。十层列表中的行数指叶子列表的数量。各档按类型对齐原始总字节数，消息大小分位数会改变。读改写会改变表项和列表长度，写回字节数单独计入。默认的 `fixed` 使用原样本的嵌套方式和载荷，不能参与等字节比较。

用 `TestSyntheticGeometry` 复核各档的对象总数、字节总数、最大行数、表大小、确定性和完整读改写。
