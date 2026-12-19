# 小 Map 的只读实验

这是一项 Go 工具链实验，独立于 Tero 的常规构建。用于评估一个问题。如果运行时允许编解码器直接读取小表中已有的键和值，省掉哈希查找和通用迭代器，完整的量长、编码和读改写能节约多少时间？

## 原理和边界

- 只改实验进程的构建视图。通过 Go 的 `-overlay` 让 `internal/runtime/maps` 读取当前表的占用位和键值槽，`maps` 包临时暴露读取入口，Tero 在量长和写入时独立调用。没有修改已安装的 Go 文件、仓库源文件、模块依赖或全局 `go env`。
- 仅命中 `map[string]string` 的单组布局。空表正常写入头，两个元素优先检查槽 0 和 1，其他模式按占用位逐个取数。用运行时自己的 `group.key` 和 `group.elem` 取值，支持分离的键值区域。已经扩容的表、只有两个元素但有目录的表、其他键值类型都回到原函数。
- 写出的键、值及长度来自本次调用。测长和写入之间可以修改内容，调用者仍需按新长度准备缓冲。Go Map 的遍历顺序不固定，启用后顺序可以变化。Thrift Map 的值语义保持不变，依赖编码字节签名的场合要另行评估。
- 不保留结果地址，不向 Go Map 写入任何数据。并发使用的前提和普通 Go Map 相同，支持多个读者。读写并行要由调用方同步。测试中的 `-race` 回退不能证明实验路径没有数据竞争。
- 只接受 Linux、gc 编译器的 amd64 或 arm64、Go 1.26.12 或 1.27.5，以及空的 `GOEXPERIMENT`。另核对三个相关 Go 源文件和 Tero 的 `enc_runtime.go` 的 SHA-256。检查能减少误用，无法承诺任意发行版或未来版本都兼容。此目录没有作为默认构建的一部分。不要把校验失败改成跳过检查。
- 代码段位于 `runtime.go.txt`、`maps.go.txt`、`codec.go.txt`。仅外部构建视图增加辅助代码。它们依赖 Go 私有实现，不能把结果归到标准 Go 分支。研究建议是争取由 Go 提供受支持的短表访问机制。

## 在干净检出中复核

以下命令在实验目录外新建临时目录。先给 `LAB` 和 `REPO` 赋绝对路径，分别指向解压的实验包、应用补丁的 Tero 根目录。确保当前 Go 的模块缓存可以构建该版本，运行期间不要切换代码或 Go 工具链。命令中的环境变量只在子 shell 内生效。

```sh
(
  set -eu
  unset GOFLAGS
  tmp=$(mktemp -d)
  overlay=$(python3 "$LAB/opt-in/overlay.py" --tests "$REPO" "$tmp/view")
  cd "$REPO"
  export FRUGAL_NO_JIT=0 FRUGAL_CONTRACT_BACKEND=jit
  go test -mod=readonly -count=1 -overlay="$overlay" -gcflags=all=-d=checkptr=2 \
      -run '^Test(Tero|ShortStrings|Reus|LargeStringSlotOwnership)' -v ./internal/jit/codec
  cd tests
  go test -mod=readonly -count=1 -overlay="$overlay" -run '^Test(APIContract|Synthetic)' \
      archetypes_test.go api_contract_test.go synthetic_*test.go
)
```

`--tests` 增加的测试覆盖全部 256 种单组槽占用方式、删除空洞、提示大容量后仅保留两个元素、扩容再删除、UTF-8 和任意字节、空字符串、64 KiB 值、缓冲区越界保护、反射写入后的读取、强制 GC 和并发读。独立复测可用主目录的 `rebuild.py --allow-probe`。

## 如何撤回

去掉编译命令中的 `-overlay`，按原命令重新构建即可。不要把它写到全局配置。若启用竞态检测、MSan 或 ASan，代码选择普通构建路径。所有实验用文件位于临时目录，不需要恢复 GOROOT。

[最终对照](../raw/encoding/gains.csv) · [单测记录](../raw/optional/finalprobe-check.log) · [原始记录复核](../audit.py)

## 原始负载复现

在完整实验包的根目录、使用支持的 Go 版本运行。下面两项都是显式启用的研究实验。默认的 simulate.py 和 Git 补丁均不包含这个入口。

```sh
OUT=$(mktemp -d)
python3 -B rerun.py grouped "$OUT/old" --allow-probe --smoke
python3 -B rerun.py joined "$OUT/four" --allow-probe --smoke
```

去掉 --smoke 并更换目标目录即可完整计时。grouped 包含历史 PR #6 对照，仅适用于该批样本。joined 分开测量双遍写入和 AppendObject。使用 [原始计时](../raw/joined/gains.csv) 时，要先固定写入方式，再判断只读原型的独立贡献。
