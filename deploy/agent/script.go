// SPDX-License-Identifier: GPL-3.0-or-later

// Package installagent embarque le script d'installation de l'agent dans
// mirador-server : la machine le télécharge en HTTPS (avec son jeton
// d'enrôlement) au lieu de le copier à la main (demande du 11/11).
package installagent

import _ "embed" // script embarqué

// Script : mirador-agent-install.sh, tel que dans le dépôt.
//
//go:embed mirador-agent-install.sh
var Script []byte

// ScriptWindows : mirador-agent-install.ps1 (Windows, SPEC § 168), avec sa
// marque d'ordre des octets UTF-8 : sans elle, Windows PowerShell 5.1 lit
// le fichier comme ANSI et abîme les accents.
//
//go:embed mirador-agent-install.ps1
var ScriptWindows []byte

// ScriptFreeBSD : mirador-agent-install-freebsd.sh (FreeBSD, SPEC § 175),
// en sh POSIX (pas de bash dans le système de base).
//
//go:embed mirador-agent-install-freebsd.sh
var ScriptFreeBSD []byte
