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
func NewHeure() *Heure {
	return &Heure{lire: lireHeureLinux, maintenant: time.Now, periode: 15 * time.Minute}
}

// lireHeureLinux : l'état d'après timedated, puis le serveur de temps d'après
// le service qui tourne. Un service pas reconnu ne change pas l'état.
func lireHeureLinux() (releveHeure, error) {
	ctx, annuler := context.WithTimeout(context.Background(), 20*time.Second)
	defer annuler()
	ok, timesyncd, serveur, err := lireHeureDBus(ctx)
	if err != nil {
		return releveHeure{}, err
	}
	r := releveHeure{EtatConnu: true, OK: ok}
	if timesyncd {
		r.Service, r.Serveur = "systemd-timesyncd", serveur
	} else {
		var suivi bool
		r.Service, r.Serveur, suivi = serveurDeTemps(adresseChrony, adresseNTP)
		r.OK = r.OK || suivi
	}
	return r, nil
}

// lireHeureDBus : une connexion par demande, refermée aussitôt. systemd
// lance timedated s'il dort ; il s'arrête seul après 30 s. systemd-timesyncd,
// lui, n'est jamais lancé par la question (FlagNoAutoStart) : s'il ne tourne
// pas, un autre service s'occupe de l'heure.
func lireHeureDBus(ctx context.Context) (ok, timesyncd bool, serveur string, err error) {
	c, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return false, false, "", err
	}
	defer func() { _ = c.Close() }()
	const lire = "org.freedesktop.DBus.Properties.Get"
	var v dbus.Variant
	err = c.Object("org.freedesktop.timedate1", "/org/freedesktop/timedate1").
		CallWithContext(ctx, lire, 0, "org.freedesktop.timedate1", "NTPSynchronized").Store(&v)
	if err != nil {
		return false, false, "", err
	}
	ok, est := v.Value().(bool)
	if !est {
		return false, false, "", errors.New("NTPSynchronized : type inattendu")
	}
	var nom dbus.Variant
	if c.Object("org.freedesktop.timesync1", "/org/freedesktop/timesync1").
		CallWithContext(ctx, lire, dbus.FlagNoAutoStart, "org.freedesktop.timesync1.Manager", "ServerName").Store(&nom) == nil {
		s, _ := nom.Value().(string)
		return ok, true, nettoyerTexte(s, maxServeurHeure), nil
	}
	return ok, false, "", nil
}
