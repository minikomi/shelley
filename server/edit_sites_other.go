//go:build !linux

package server

func discoverEditSites() ([]editSite, error) { return []editSite{}, nil }
