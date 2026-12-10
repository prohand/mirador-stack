// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import (
	"testing"
	"time"

	"mirador-stack/internal/agent/journal"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/protocole"
)

// SPEC § 181 (revue du 10/12) : sous journald, SYSLOG_IDENTIFIER (déclaré
// par l'émetteur) ne suffit plus ; « logger -t sshd » et « logger -t
// kernel » lancés par un compte ordinaire ne comptent pas.
func TestOrigineJournald(t *testing.T) {
	lot := NewLot("h", "journal", "s", "e", 1<<20)
	tr := NewTraitement(Options{Debit: 1000, Rafale: 1000}, lot, nil)
	var vus []protocole.EvenementAgent
	tr.SignalerConnexions(func(e protocole.EvenementAgent) { vus = append(vus, e) })
	ligne := func(msg, ident, transport, uid, comm, unite string) *journal.Entree {
		return &journal.Entree{Temps: time.Now(), Message: msg, Priorite: 5, Ident: ident, Transport: transport,
			UID: uid, Comm: comm, Unite: unite, Journald: true}
	}
	// Fausses lignes : compte ordinaire, identifiant imité.
	faux := []*journal.Entree{
		ligne("Accepted password for root from 203.0.113.9 port 4242 ssh2", "sshd", "syslog", "1000", "logger", "session-3.scope"),
		ligne("Failed password for root from 203.0.113.9 port 4242 ssh2", "sshd", "syslog", "1000", "logger", "session-3.scope"),
		// Programme renommé « sshd » (prctl, copie de logger) : _COMM imité, pas _UID.
		ligne("Accepted password for root from 203.0.113.9 port 4242 ssh2", "sshd", "syslog", "1000", "sshd", "session-3.scope"),
		// Sans pam_systemd, le shell reste dans ssh.service : _UID le trahit.
		ligne("Accepted password for root from 203.0.113.9 port 4242 ssh2", "sshd", "syslog", "1000", "logger", "ssh.service"),
		ligne("Out of memory: Killed process 1234 (postgres) total-vm:1kB", "kernel", "syslog", "1000", "logger", "session-3.scope"),
		ligne("blk_update_request: I/O error, dev sda, sector 1", "kernel", "journal", "1000", "python3", "session-3.scope"),
	}
	for _, e := range faux {
		tr.Traiter(e)
	}
	if len(vus) != 0 {
		t.Errorf("fausse connexion SSH signalée : %+v", vus)
	}
	if got := compteurs(tr); got["mirador_logs_ssh_auth_failures_total"] != 0 || got["mirador_logs_kernel_disk_errors_total"] != 0 || got["mirador_logs_oom_kills_total|postgres"] != 0 {
		t.Errorf("compteurs gonflés par de fausses lignes : %v", got)
	}

	// Vraies lignes : sshd (root), sshd-session (OpenSSH 9.8+), noyau.
	vrais := []*journal.Entree{
		ligne("Accepted publickey for admin from 198.51.100.23 port 52344 ssh2", "sshd", "syslog", "0", "sshd", "ssh.service"),
		ligne("Accepted publickey for bob from 198.51.100.24 port 52344 ssh2", "sshd-session", "syslog", "0", "sshd-session", "ssh.service"),
		ligne("Failed password for root from 203.0.113.9 port 4242 ssh2", "sshd", "syslog", "0", "sshd", "sshd@1-10.0.0.1:22-203.0.113.9:4242.service"),
		ligne("Out of memory: Killed process 1234 (postgres) total-vm:1kB", "kernel", "kernel", "", "", ""),
		ligne("blk_update_request: I/O error, dev sda, sector 1", "kernel", "kernel", "", "", ""),
	}
	for _, e := range vrais {
		tr.Traiter(e)
	}
	if len(vus) != 2 {
		t.Errorf("vraies connexions SSH : %+v", vus)
	}
	got := compteurs(tr)
	if got["mirador_logs_ssh_auth_failures_total"] != 1 || got["mirador_logs_kernel_disk_errors_total"] != 1 || got["mirador_logs_oom_kills_total|postgres"] != 1 {
		t.Errorf("vraies lignes mal comptées : %v", got)
	}
}

// Sources sans champ sûr (fichier syslog de FreeBSD) : comportement inchangé.
func TestOrigineSansJournald(t *testing.T) {
	lot := NewLot("h", "journal", "s", "e", 1<<20)
	tr := NewTraitement(Options{Debit: 1000, Rafale: 1000}, lot, nil)
	tr.Traiter(&journal.Entree{Temps: time.Now(), Message: "Failed password for root from 203.0.113.9 port 22 ssh2", Ident: "sshd", Transport: "syslog"})
	tr.Traiter(&journal.Entree{Temps: time.Now(), Message: "Out of memory: Killed process 1 (java)", Ident: "kernel", Transport: "syslog"})
	got := compteurs(tr)
	if got["mirador_logs_ssh_auth_failures_total"] != 1 || got["mirador_logs_oom_kills_total|java"] != 1 {
		t.Errorf("FreeBSD : %v", got)
	}
}

func compteurs(tr *Traitement) map[string]float64 {
	b := metrics.NewBatch(64, nil)
	b.Reset(0)
	tr.Metriques(b)
	got := map[string]float64{}
	for i := range b.Samples {
		s := &b.Samples[i]
		k := s.Name
		for _, l := range s.Labels[:s.N] {
			k += "|" + l.Value
		}
		got[k] = s.Value
	}
	return got
}
