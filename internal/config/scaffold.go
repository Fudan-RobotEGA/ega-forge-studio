package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

type scaffoldFile struct {
	path     string
	contents string
}

var scaffoldFiles = []scaffoldFile{
	{"robot.hpp", `#pragma once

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
`},
	{"robot.cpp", `#include "robot.hpp"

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
`},
	{"context.hpp", `#pragma once

#include <cstdint>

namespace ega::app
{
    struct Context
    {
        struct Cycle
        {
            std::uint32_t stamp{0U};
            float         dt{0.0F};
        };

        struct Command
        {
        };

        Cycle cycle{};
    };
}
`},
	{"pipeline/pipeline.hpp", `#pragma once

#include "../context.hpp"
#include "../robot.hpp"

namespace ega::app::pipeline
{
    void init(Robot& robot, Context& context);

    void input(Robot& robot, Context& context);

    void update(Robot& robot, Context& context);

    void output(Robot& robot, Context& context);
}
`},
	{"pipeline/init.cpp", `#include "pipeline.hpp"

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
`},
	{"pipeline/input.cpp", `#include "pipeline.hpp"

namespace ega::app::pipeline
{
    void input(Robot& robot, Context& context)
    {
        (void)robot; (void)context;
    }
}
`},
	{"pipeline/update.cpp", `#include "pipeline.hpp"

namespace ega::app::pipeline
{
    void update(Robot& robot, Context& context)
    {
        // 推进状态机：每个控制周期一次，传入真实经过时间。
        // 判定在行为之前，转移在拍末生效，目标状态的行为从下一拍开始。
        ega::generated::fsm::step(robot, context, context.cycle.dt);
    }
}
`},
	{"pipeline/output.cpp", `#include "pipeline.hpp"

namespace ega::app::pipeline
{
    void output(Robot& robot, Context& context)
    {
        (void)robot; (void)context;
    }
}
`},
	{"system.hpp", `#pragma once

#include "context.hpp"
#include "robot.hpp"

namespace ega::app
{
    extern Robot   robot;
    extern Context context;
} // namespace ega::app
`},
	{"system.cpp", `#include "system.hpp"

namespace ega::app
{
    Robot   robot;
    Context context;
} // namespace ega::app
`},
	{"tasks/tasks.hpp", `#pragma once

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
`},
	{"tasks/comm_tx.cpp", `#include "tasks.hpp"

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
`},
	{"tasks/pipeline.cpp", `#include "tasks.hpp"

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
`},
	{"tasks/start.cpp", `#include "tasks.hpp"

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
`},
}

// ScaffoldProject 补齐缺失的 app 模板文件，返回新建的文件路径。
func ScaffoldProject(root string) ([]string, error) {
	appDirectory := filepath.Join(root, "app")
	for _, directory := range []string{"pipeline", "tasks"} {
		if err := os.MkdirAll(filepath.Join(appDirectory, directory), 0o755); err != nil {
			return nil, &ConfigError{Message: "创建 app/" + directory + " 目录失败: " + err.Error()}
		}
	}

	created := make([]string, 0, len(scaffoldFiles)+1)
	for _, file := range scaffoldFiles {
		target := filepath.Join(appDirectory, filepath.FromSlash(file.path))
		exists, err := pathExists(target)
		if err != nil {
			return nil, err
		}
		if exists {
			continue
		}
		if err := os.WriteFile(target, []byte(file.contents), 0o644); err != nil {
			return nil, &ConfigError{Message: "写入 " + target + " 失败: " + err.Error()}
		}
		created = append(created, target)
	}

	templatePath := filepath.Join(appDirectory, "main.cpp.template")
	mainPath := filepath.Join(appDirectory, "main.cpp")
	exists, err := pathExists(mainPath)
	if err != nil {
		return nil, err
	}
	if !exists {
		contents, readErr := os.ReadFile(templatePath)
		if readErr != nil {
			return nil, &ConfigError{Message: "读取模板 " + templatePath + " 失败: " + readErr.Error()}
		}
		if err := os.WriteFile(mainPath, contents, 0o644); err != nil {
			return nil, &ConfigError{Message: "写入 " + mainPath + " 失败: " + err.Error()}
		}
		created = append(created, mainPath)
	}
	return created, nil
}

// ScaffoldFsmActions 补齐状态机的动作类骨架，返回新建的文件路径。
//
// 动作类归用户所有：这里只写一份起点（类骨架 + 契约声明 + 空实现），
// 已存在的文件一律不动。契约缺成员由编译器报错，不由脚手架覆盖。
func ScaffoldFsmActions(root string, machines []*FsmMachine) ([]string, error) {
	created := make([]string, 0, len(machines)*2)
	for _, machine := range machines {
		directory := filepath.Join(root, "app", "fsm")
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return nil, &ConfigError{Message: "创建 app/fsm 目录失败: " + err.Error()}
		}
		sources := []struct {
			name     string
			contents string
		}{
			{machine.Name + "_actions.hpp", RenderFsmActionsHeader(machine)},
			{machine.Name + "_actions.cpp", RenderFsmActionsSource(machine)},
		}
		for _, source := range sources {
			target := filepath.Join(directory, source.name)
			exists, err := pathExists(target)
			if err != nil {
				return nil, err
			}
			if exists {
				continue
			}
			if err := os.WriteFile(target, []byte(source.contents), 0o644); err != nil {
				return nil, &ConfigError{Message: "写入 " + target + " 失败: " + err.Error()}
			}
			created = append(created, target)
		}
	}
	return created, nil
}

func pathExists(target string) (bool, error) {
	_, err := os.Stat(target)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, &ConfigError{Message: "检查 " + target + " 失败: " + err.Error()}
}
