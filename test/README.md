# 测试目录

| 范围 | 单元测试 | 集成测试 |
| --- | --- | --- |
| Game | game/test/unit | game/test/integration |
| Gateway | gateway/test/unit_test | gateway/test/integration_test |
| Room | room/test/unit_test | room/test/integration_test |
| UserData | userData/userdata/src/test 下的 unit_test | 同目录的 integration_test |

在对应 Go 模块中运行 `go test ./test/...`，需要竞态检查时使用 `go test -race ./...`。单独运行某个分类时带上 `/...` 以包含子目录。

跨服务脚本及独立 Compose 环境位于 test/e2e。在仓库根目录运行 `python3 -B test/e2e/match_e2e.py --recruitment`。真实环境的冒烟脚本可能写入数据或重启服务，使用前确认目标环境。

## 新增测试

优先从测试目录直接导入被测包。必须访问包内私有状态的用例放入相应的白盒测试子目录。Go 按目录编译，白盒目录中以 source_ 开头的文件是指向原源码的相对符号链接，仅在测试时编译。不要编辑这些链接或对其批量格式化，修改代码请在原包进行。检出仓库时需启用符号链接。白盒测试编译为独立测试包，按原包路径统计覆盖率时不包含这部分执行。

在根目录运行 `python3 test/check_layout.py` 检查位置和链接。上述白盒包增加源文件后用 `python3 test/check_layout.py --sync` 补齐新链接；删除、重命名时一并移除失效链接。
