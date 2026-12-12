#include "tasks.hpp"

#include "FreeRTOS.h"
#include "task.h"

#include <cstdint>

#include "comm/comm.hpp"
#include "usb_device.h"

namespace ega::app::tasks::comm_tx
{
    namespace
    {
        constexpr UBaseType_t   priority    = 7U;
        constexpr std::uint32_t stack_words = 768U;

        StaticTask_t control{};
        StackType_t  stack[stack_words]{};
        TaskHandle_t handle{};

        void notify_from_task()
        {
            if (handle != nullptr)
            {
                (void)xTaskNotifyGive(handle);
            }
        }

        void notify_from_isr()
        {
            if (handle == nullptr ||
                xTaskGetSchedulerState() == taskSCHEDULER_NOT_STARTED)
            {
                return;
            }

            BaseType_t woken = pdFALSE;
            vTaskNotifyGiveFromISR(handle, &woken);
            portYIELD_FROM_ISR(woken);
        }

        [[noreturn]] void run(void* argument)
        {
            (void)argument;

            // USB 中间件需要任务上下文；初始化后先清掉启动前积压的发送帧。
            MX_USB_DEVICE_Init();
            ega::comm::tx_poll();

            for (;;)
            {
                (void)ulTaskNotifyTake(pdTRUE, portMAX_DELAY);
                ega::comm::tx_poll();
            }
        }
    } // namespace

    bool create()
    {
        ega::comm::set_tx_notify(notify_from_task, notify_from_isr);
        handle = xTaskCreateStatic(run,
                                   "comm_tx",
                                   stack_words,
                                   nullptr,
                                   priority,
                                   stack,
                                   &control);
        return handle != nullptr;
    }
} // namespace ega::app::tasks::comm_tx
