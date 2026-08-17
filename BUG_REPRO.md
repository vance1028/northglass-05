# Bug Reproduction

## 包的性质

当前 test_model_fix 保存的是被测模型修复后的结果源码，不是初始含 Bug 源码。要复现原始缺陷，必须检出下面固定的 parent SHA；不要在当前修复结果源码上期待重新出现修复前失败。生成系统使用的可信验证补丁和完整验证日志仅在本地留存，不提交到结果分支。

## 问题现象

后台调度器正常启动并停止后，再次发出停止请求会触发 close of closed channel panic。请修复，使重复停止安全且幂等，同时保持首次停止等待后台循环退出和正常周期任务执行的行为。

## 含 Bug 版本

- 仓库：vance1028/northglass-05
- 仓库地址：https://github.com/vance1028/northglass-05.git
- parent SHA：2f0e4ebe7b8b79993b2d54e4f05e93f74a8a0a4a

## 复现步骤

```bash
git clone -- https://github.com/vance1028/northglass-05.git bug-repro
cd bug-repro
git checkout --detach 2f0e4ebe7b8b79993b2d54e4f05e93f74a8a0a4a
go test ./internal/scheduler -run TestScheduler_StartStop -count=1 -v
```

## 双架构完整错误信息

### linux/amd64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/scheduler -run TestScheduler_StartStop -count=1 -v
=== RUN   TestScheduler_StartStop
--- FAIL: TestScheduler_StartStop (0.02s)
panic: close of closed channel [recovered, repanicked]

goroutine 19 [running]:
testing.tRunner.func1.2({0x5984c0, 0x5d8fe0})
	/usr/local/go/src/testing/testing.go:1974 +0x232
testing.tRunner.func1()
	/usr/local/go/src/testing/testing.go:1977 +0x349
panic({0x5984c0?, 0x5d8fe0?})
	/usr/local/go/src/runtime/panic.go:860 +0x13a
github.com/arcticexpress/coldchain/internal/scheduler.(*Scheduler).Stop(...)
	/app/internal/scheduler/scheduler.go:55
github.com/arcticexpress/coldchain/internal/scheduler.TestScheduler_StartStop(0x39fc2eaf8248)
	/app/internal/scheduler/scheduler_test.go:70 +0x23d
testing.tRunner(0x39fc2eaf8248, 0x5d7528)
	/usr/local/go/src/testing/testing.go:2036 +0xea
created by testing.(*T).Run in goroutine 1
	/usr/local/go/src/testing/testing.go:2101 +0x4c5
FAIL	github.com/arcticexpress/coldchain/internal/scheduler	0.026s
FAIL

```

stderr：

```text
warning: internal/scheduler/scheduler_test.go has type 100755, expected 100644
warning: internal/scheduler/scheduler_test.go has type 100755, expected 100644

```

### linux/arm64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/scheduler -run TestScheduler_StartStop -count=1 -v
=== RUN   TestScheduler_StartStop
--- FAIL: TestScheduler_StartStop (0.06s)
panic: close of closed channel [recovered, repanicked]

goroutine 33 [running]:
testing.tRunner.func1.2({0x18f2e0, 0x1cfce0})
	/usr/local/go/src/testing/testing.go:1974 +0x1a0
testing.tRunner.func1()
	/usr/local/go/src/testing/testing.go:1977 +0x318
panic({0x18f2e0?, 0x1cfce0?})
	/usr/local/go/src/runtime/panic.go:860 +0x12c
github.com/arcticexpress/coldchain/internal/scheduler.(*Scheduler).Stop(...)
	/app/internal/scheduler/scheduler.go:55
github.com/arcticexpress/coldchain/internal/scheduler.TestScheduler_StartStop(0x31bf765d4248)
	/app/internal/scheduler/scheduler_test.go:70 +0x1e8
testing.tRunner(0x31bf765d4248, 0x1ce240)
	/usr/local/go/src/testing/testing.go:2036 +0xc4
created by testing.(*T).Run in goroutine 1
	/usr/local/go/src/testing/testing.go:2101 +0x3a8
FAIL	github.com/arcticexpress/coldchain/internal/scheduler	0.237s
FAIL

```

stderr：

```text
warning: internal/scheduler/scheduler_test.go has type 100755, expected 100644
warning: internal/scheduler/scheduler_test.go has type 100755, expected 100644

```

## 通过条件

定向测试证明重复停止不再 panic；internal/scheduler、全量测试、构建和 vet 通过；相关包和全量 -race 验证通过。
