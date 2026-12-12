#pragma once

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
