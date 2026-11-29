// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"bytes"
	"errors"
	"io/fs"
	"path/filepath"

	"mirador-stack/internal/agent/metrics"
)

// --- Limites du noyau : suivi de connexions, descripteurs de fichiers ---------
//
// Revue du 29/11 : deux tables du noyau qui, pleines, cassent un service
// sans autre signe (« nf_conntrack: table full, dropping packet »,
// « Too many open files »). Mêmes noms que node_exporter :
//   - node_nf_conntrack_entries, node_nf_conntrack_entries_limit
//     (/proc/sys/net/netfilter/nf_conntrack_count et _max ; rien si le
//     module n'est pas chargé) ;
//   - node_filefd_allocated, node_filefd_maximum (/proc/sys/fs/file-nr,
//     champs 1 et 3).
//
// Dans un conteneur (SPEC § 125), file-nr montre les compteurs de l'HÔTE :
// ignoré (c'est l'agent de l'hôte qui les surveille). Le suivi de
// connexions, lui, est propre au réseau du conteneur : gardé.
//
// Coût : trois petits fichiers lus par cycle (quelques µs), sans allocation.

// Noyau produit les séries ci-dessus.
type Noyau struct {
	conntrackCompte, conntrackMax, fileNr string
	sansFichiers                          bool // conteneur : file-nr de l'hôte
	lect                                  lecteur
}

// NewNoyau crée le collecteur. dansConteneur : file-nr ignoré.
func NewNoyau(proc string, dansConteneur bool) *Noyau {
	return &Noyau{
		conntrackCompte: filepath.Join(proc, "sys", "net", "netfilter", "nf_conntrack_count"),
		conntrackMax:    filepath.Join(proc, "sys", "net", "netfilter", "nf_conntrack_max"),
		fileNr:          filepath.Join(proc, "sys", "fs", "file-nr"),
		sansFichiers:    dansConteneur,
	}
}

func (n *Noyau) Nom() string { return "noyau" }
func (n *Noyau) Lent() bool  { return false }

// lireEntier : premier nombre du fichier ; ok faux si absent ou illisible.
func (n *Noyau) lireEntier(chemin string) (uint64, bool) {
	data, err := n.lect.lire(chemin)
	if err != nil {
		return 0, false
	}
	return entier(bytes.TrimSpace(data))
}

func (n *Noyau) Collecter(b *metrics.Batch) error {
	// Suivi de connexions : les deux valeurs ou rien.
	if compte, ok := n.lireEntier(n.conntrackCompte); ok {
		if limite, ok := n.lireEntier(n.conntrackMax); ok {
			b.Add("node_nf_conntrack_entries", float64(compte))
			b.Add("node_nf_conntrack_entries_limit", float64(limite))
		}
	}
	if n.sansFichiers {
		return nil
	}
	// file-nr : « alloués  libres(toujours 0)  maximum ».
	data, err := n.lect.lire(n.fileNr)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	alloues, reste := champSuivant(bytes.TrimSpace(data))
	_, reste = champSuivant(reste)
	maximum, _ := champSuivant(reste)
	a, ok1 := entier(alloues)
	m, ok2 := entier(maximum)
	if !ok1 || !ok2 {
		return errors.New(n.fileNr + " : format inattendu")
	}
	b.Add("node_filefd_allocated", float64(a))
	b.Add("node_filefd_maximum", float64(m))
	return nil
}
