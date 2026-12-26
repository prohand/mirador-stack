// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"context"
	"errors"
	"time"

	"github.com/godbus/dbus/v5"
)

// NewHeure : lecture par le bus système (org.freedesktop.timedate1). Appeler
// adjtimex directement est refusé à l'agent (ProtectClock de son unité).
func NewHeure() *Heure { return &Heure{lire: lireHeureDBus, maintenant: time.Now} }

// lireHeureDBus : une connexion par demande, refermée aussitôt. systemd
// lance timedated s'il dort ; il s'arrête seul après 30 s.
func lireHeureDBus() (bool, error) {
	ctx, annuler := context.WithTimeout(context.Background(), 20*time.Second)
	defer annuler()
	c, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return false, err
	}
	defer func() { _ = c.Close() }()
	var v dbus.Variant
	err = c.Object("org.freedesktop.timedate1", "/org/freedesktop/timedate1").
		CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.freedesktop.timedate1", "NTPSynchronized").Store(&v)
	if err != nil {
		return false, err
	}
	ok, est := v.Value().(bool)
	if !est {
		return false, errors.New("NTPSynchronized : type inattendu")
	}
	return ok, nil
}
