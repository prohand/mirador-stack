// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package main

import "errors"

// lancerService : rien hors de Windows (systemd lance le programme normalement).
func lancerService([]string) (int, bool) { return 0, false }

// gererService : seulement sous Windows (sous Linux, le script d'installation
// écrit l'unité systemd).
func gererService(string, string) error {
	return errors.New("-service n'existe que sous Windows")
}

// fermerDossiers : seulement sous Windows (sous Linux, le script s'en charge).
func fermerDossiers() error { return nil }

// installerDepuisMSI : seulement sous Windows.
func installerDepuisMSI(planMSI) error {
	return errors.New("-msi n'existe que sous Windows")
}
