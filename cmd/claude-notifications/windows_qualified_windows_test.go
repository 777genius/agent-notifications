//go:build windows

package main

import "github.com/777genius/agent-notifications/internal/windowscallback"

// The Windows route tests exercise the callback itself, so the shipped
// qualification gate is open for them.
func init() { windowscallback.Qualified = true }
