//go:build !windows && !darwin && !linux

package main

import "context"

func listInstalledApps(context.Context) ([]appEntry, error) {
	return nil, nil
}
