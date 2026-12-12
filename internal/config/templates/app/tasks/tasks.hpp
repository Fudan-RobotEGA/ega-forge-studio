#pragma once

namespace ega::app::tasks
{
    /// 创建静态任务并启动调度器；正常路径不返回。
    [[noreturn]] void start();
} // namespace ega::app::tasks

namespace ega::app::tasks::comm_tx
{
    /// 创建 Comm TX 任务并绑定发送通知回调。
    bool create();
} // namespace ega::app::tasks::comm_tx

namespace ega::app::tasks::pipeline
{
    /// 创建 500 Hz Pipeline 任务。
    bool create();
} // namespace ega::app::tasks::pipeline
