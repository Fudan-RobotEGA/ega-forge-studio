#include "tasks.hpp"

#include "FreeRTOS.h"
#include "task.h"

#include "bsp/system.hpp"

namespace ega::app::tasks
{
    [[noreturn]] void start()
    {
        if (!comm_tx::create() || !pipeline::create())
        {
            ega::bsp::system::error_handler(
                ega::bsp::system::ErrorCode::init_failed);
        }

        vTaskStartScheduler();
        ega::bsp::system::error_handler(
            ega::bsp::system::ErrorCode::init_failed);
    }
} // namespace ega::app::tasks
