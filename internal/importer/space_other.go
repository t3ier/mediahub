//go:build !linux

package importer

func freeBytes(string) (uint64, bool) { return 0, false }

// Space n'est mesuré que sous Linux.
func Space(string) (uint64, uint64, bool) { return 0, 0, false }

// Mounted n'est connu que sous Linux.
func Mounted(string) bool { return true }

// VolumeProblem n'est connu que sous Linux.
func VolumeProblem(string) string { return "" }
