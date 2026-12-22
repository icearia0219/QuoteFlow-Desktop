//go:build !windows

package main

import "errors"

func hiddenLine() (string, error) { return "", errors.New("Windows console required") }
