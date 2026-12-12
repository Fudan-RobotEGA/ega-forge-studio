#include "pipeline.hpp"

namespace ega::app::pipeline
{
    void update(Robot& robot, Context& context)
    {
        // 推进状态机：每个控制周期一次，传入真实经过时间。
        // 判定在行为之前，转移在拍末生效，目标状态的行为从下一拍开始。
        ega::generated::fsm::step(robot, context, context.cycle.dt);
    }
}
