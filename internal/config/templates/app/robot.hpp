#pragma once

#include <cstdint>

#include "generated/device_instances_generated.hpp"
#include "generated/fsm_robots_generated.hpp"

namespace ega::app
{
    class Robot
    {
    public:
        Robot();
        Robot(const Robot&) = delete;
        Robot& operator=(const Robot&) = delete;
        bool init();
        void update();

        bool safety_update();
        void safety_output();
        bool set_output_allowed(bool allowed);
        bool output_allowed() const;

        EGA_ROBOT_DEVICE_MEMBERS

        EGA_ROBOT_FSM_MEMBERS

    private:
        void disable_all();
        void restore_all();
        bool begin_fault();
        void advance_restart();

        enum class FaultState
        {
            none,
            draining,
        };

        bool          output_allowed_{false};
        FaultState    fault_state_{FaultState::none};
        std::uint16_t restart_countdown_{0};
    };
}

#include "generated/robot_safety_generated.hpp"
