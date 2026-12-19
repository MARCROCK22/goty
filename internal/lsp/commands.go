package lsp

import (
	"context"
	"sync"
	"time"
)

// commandsTimeout is how long goty-lsp waits at the end for its go commands before
// it kills them. Most take less, and the go command removes its temporary files only
// if it ends by itself. An editor does not wait much for goty-lsp.
const commandsTimeout = time.Second

// commands are the go commands that goty-lsp runs in the background. It waits for
// them at the end: they run in a directory of the user, which nobody can remove on
// Windows then, and they use temporary files that goty-lsp has to remove.
type commands struct {
	ctx    context.Context // of all the go commands
	cancel context.CancelFunc

	mu      sync.Mutex
	ended   bool
	running sync.WaitGroup
}

func newCommands() *commands {
	ctx, cancel := context.WithCancel(context.Background())
	return &commands{ctx: ctx, cancel: cancel}
}

// start returns what to call after running some commands and removing their files. It
// is nil if goty-lsp ends and there is no time for them.
func (c *commands) start() (done func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended {
		return nil
	}
	c.running.Add(1)
	return c.running.Done
}

// end waits for the commands, and kills those that take too long.
func (c *commands) end() {
	c.mu.Lock()
	c.ended = true
	c.mu.Unlock()
	defer c.cancel()
	done := make(chan struct{})
	go func() {
		c.running.Wait()
		close(done)
	}()
	for range 2 {
		select {
		case <-done:
			return
		case <-time.After(commandsTimeout):
			c.cancel()
		}
	}
}
