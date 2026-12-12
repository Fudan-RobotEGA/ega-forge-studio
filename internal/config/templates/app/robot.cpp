#include "robot.hpp"

namespace ega::app
{
    Robot::Robot()
        : EGA_ROBOT_DEVICE_CONSTRUCTOR_INITIALIZERS
    {
        output_allowed_ = ega::generated::robot_safety::master_enable;
    }

    bool Robot::init()
    {
        EGA_ROBOT_DEVICE_INIT
        return true;
    }

    void Robot::update()
    {
        EGA_ROBOT_DEVICE_UPDATE
        EGA_ROBOT_DEVICE_TICK
    }
}
