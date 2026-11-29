//go:build !windows

package main

// initConsoleUTF8 is a no-op outside Windows: Unix terminals are UTF-8 already.
func initConsoleUTF8() {}
