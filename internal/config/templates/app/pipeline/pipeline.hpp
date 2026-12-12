#pragma once

#include "../context.hpp"
#include "../robot.hpp"

namespace ega::app::pipeline
{
    void init(Robot& robot, Context& context);

    void input(Robot& robot, Context& context);

    void update(Robot& robot, Context& context);

    void output(Robot& robot, Context& context);
}
