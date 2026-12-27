//go:build !linux

package web

func refusEcriture(string) refus { return refusAucun }
