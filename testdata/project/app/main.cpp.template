// Copied into app/main.cpp only when that file is absent; edit main.cpp afterward.
#include "main.h"

#include "bsp/system.hpp"
#include "debug/buzzer.hpp"
#include "generated/var_table_generated.hpp"
#include "robot.hpp"
#include "runtime/runtime.hpp"
#include "system.hpp"
#include "tasks/tasks.hpp"

[[noreturn]] int main()
{
    // 初始化 HAL、BSP、Comm 和 Debug 等运行时基础设施。
    ega::runtime::init();

    // 将 Debug VarTable 请求绑定到配置生成的参数存储。
    ega::generated::var_table::bind();

    // Robot 初始化失败时进入系统错误处理，不继续创建任务。
    if (!ega::app::robot.init())
    {
        ega::bsp::system::error_handler(
            ega::bsp::system::ErrorCode::init_failed);
    }

    // 播放启动提示音；实际发声由 Pipeline 中的 buzzer::poll() 推进。
    (void)ega::debug::buzzer::play(ega::debug::buzzer::Preset::ready);

    // 创建静态任务并启动调度器；正常路径不会返回。
    ega::app::tasks::start();
}
