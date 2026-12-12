#include "pipeline.hpp"

#include "generated/robot_startup_generated.hpp"

namespace ega::app::pipeline
{
    void init(Robot& robot, Context& context)
    {
        // 生成代码：关闭全部执行器，把设备初始化留给下面的用户代码。
        ega::generated::robot_startup::prepare(robot);

        // 输出许可若由应用决定，在这里打开；配置 master_enable: true 时无需这一行。
        // robot.set_output_allowed(true);

        // 生成代码：等输出许可、恢复执行器、补零命令，再确认执行器在线。
        ega::generated::robot_startup::enable(robot);

        // 用户代码：执行器已在线，在这里初始化估计器、控制器和 Context。
        // 需要额外设备时可直接复用生成的 wait_imu / wait_referee / wait_remote。
        //
        // if (!ega::generated::robot_startup::wait_imu(robot))
        // {
        //     ega::bsp::system::restart();
        // }
        (void)context;
    }
}
