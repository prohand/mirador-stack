// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"strings"
	"syscall"

	"mirador-stack/internal/agent/metrics"
)

// lireUname : étiquettes de node_uname_info (appel système uname).
func lireUname() ([6]metrics.Label, error) {
	var ut syscall.Utsname
	if err := syscall.Uname(&ut); err != nil {
		return [6]metrics.Label{}, err
	}
	return [6]metrics.Label{
		metrics.L("domainname", chaineUts(ut.Domainname[:])),
		metrics.L("machine", chaineUts(ut.Machine[:])),
		metrics.L("nodename", chaineUts(ut.Nodename[:])),
		metrics.L("release", chaineUts(ut.Release[:])),
		metrics.L("sysname", chaineUts(ut.Sysname[:])),
		metrics.L("version", chaineUts(ut.Version[:])),
	}, nil
}

// chaineUts convertit un champ de Utsname (octets terminés par 0).
func chaineUts[T int8 | uint8](champ []T) string {
	var sb strings.Builder
	for _, c := range champ {
		if c == 0 {
			break
		}
		sb.WriteByte(byte(c))
	}
	return sb.String()
}
