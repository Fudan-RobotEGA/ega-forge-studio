#include "tasks.hpp"

#include "FreeRTOS.h"
#include "task.h"

#include <cstdint>

#include "bsp/dwt.hpp"
#include "bsp/iwdg.hpp"
#include "comm/comm.hpp"
#include "debug/buzzer.hpp"
#include "debug/debug.hpp"
#include "generated/var_table_generated.hpp"
#include "pipeline/pipeline.hpp"
#include "robot.hpp"
#include "system.hpp"

namespace ega::app::tasks::pipeline
{
    namespace
    {
        constexpr UBaseType_t   priority    = 6U;
        constexpr std::uint32_t stack_words = 1024U;
        constexpr TickType_t    period      = pdMS_TO_TICKS(2U);

        StaticTask_t control{};
        StackType_t  stack[stack_words]{};

        [[noreturn]] void run(void* argument)
        {
            (void)argument;

            ega::app::pipeline::init(ega::app::robot, ega::app::context);

            TickType_t    last_wake     = xTaskGetTickCount();
            std::uint64_t last_cycle_us = ega::bsp::dwt::time_us();
            for (;;)
            {
                // 落后一个周期以上时直接跳过本拍，不追帧累积 dt。
                if (xTaskDelayUntil(&last_wake, period) == pdFALSE)
                {
                    // 重新对齐到当前时刻，避免按错过的截止时间连续空转。
                    last_wake = xTaskGetTickCount();
                    continue;
                }

                const std::uint64_t now_us = ega::bsp::dwt::time_us();
                ega::app::context.cycle.dt =
                    static_cast<float>(now_us - last_cycle_us) * 1.0e-6F;
                last_cycle_us = now_us;
                ++ega::app::context.cycle.stamp;

                ega::comm::rx_poll();
                ega::debug::rx_poll_all();
                ega::generated::var_table::apply();
                ega::app::robot.update();

                ega::app::pipeline::input(ega::app::robot,
                                           ega::app::context);
                ega::app::pipeline::update(ega::app::robot,
                                            ega::app::context);

                if (ega::app::robot.safety_update())
                {
                    ega::app::pipeline::output(ega::app::robot,
                                                ega::app::context);
                }

                ega::debug::tx_poll_once();
                ega::debug::buzzer::poll();
                ega::bsp::iwdg::feed();
            }
        }
    } // namespace

    bool create()
    {
        TaskHandle_t handle = xTaskCreateStatic(run,
                                                "pipeline",
                                                stack_words,
                                                nullptr,
                                                priority,
                                                stack,
                                                &control);
        return handle != nullptr;
    }
} // namespace ega::app::tasks::pipeline
