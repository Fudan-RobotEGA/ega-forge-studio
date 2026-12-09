```mermaid
stateDiagram-v2
    direction TB

    [*] --> idle
    idle --> init
    init --> run
    run --> idle
```