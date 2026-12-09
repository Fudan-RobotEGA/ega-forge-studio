# 底盘状态机
#
# 正文里第一个 ```mermaid 代码块就是状态图。边标签里只有三种机器属性：
# when(条件) 是守卫，timeout(毫秒) 是源状态驻留超时，via(动作...) 是这一跳
# 经过的过渡动作；其余文字只是文档，生成器会忽略。
#
# 边标签语法与展开规则见 doc/design/state_machine.md。

```mermaid
stateDiagram-v2
    direction TB

    [*] --> idle

    idle --> calibrate : when(remote_calibrate) via(exit_idle, enter_calibrate)
    calibrate --> tracking : when(calibrated) via(exit_calibrate, enter_tracking)
    calibrate --> fault : timeout(3000)
    tracking --> idle : when(target_lost) via(exit_tracking, enter_idle)
    fault --> idle : when(reset) via(exit_fault, enter_idle)
```
