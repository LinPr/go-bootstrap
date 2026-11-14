# go-bootstrap/task

A generic concurrent task pool.

## Installation

```bash
go get github.com/LinPr/go-bootstrap/task
```

## Features

- Concurrent execution with a fixed number of workers
- Results returned in submission order
- Works with any generic type
- Cancellation via `context.Context`

## Usage

```go
package main

import (
	"context"
	"fmt"

	"github.com/LinPr/go-bootstrap/task"
)

func main() {
	pool := task.NewTaskPool[int](5)

	for i := 0; i < 10; i++ {
		v := i
		pool.Submit(func(ctx context.Context) int {
			return v * 2
		})
	}

	results := pool.Run(context.Background())
	for i, v := range results {
		fmt.Printf("task %d => %d\n", i, v)
	}
}
```

## Test

```bash
cd task && go test ./...
```
