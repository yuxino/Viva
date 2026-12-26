//go:build viva_qa

package main

// Only the isolated UI test build accepts a process-local test driver.
import _ "github.com/egoist/mygo/plugins/automation"
