// SPDX-License-Identifier: GPL-3.0-or-later

package taches

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Lire : une requête instantanée sur tout le parc
// (alertes.Lecteur.InstantParc ou cache de la console).
type Lire func(expr string) ([]alertes.Echantillon, error)

// DeMachine : la même lecture, pour une seule machine (SPEC § 625). La fiche
// d'une machine ne lit plus les tâches de tout le parc.
func (l Lire) DeMachine(machine string) Lire {
	filtre := "{instance=" + strconv.Quote(machine) + "}"
	return func(expr string) ([]alertes.Echantillon, error) { return l(expr + filtre) }
}

// Detectee : tâche vue dans les métriques des agents (suivie ou non).
type Detectee struct {
	Machine, Source, Nom string
	Releve               Releve
	// Emetteur : qui envoie ce relevé, l'agent de la machine ou son
	// collecteur (étiquette « collecteur », posée par le serveur).
	Emetteur string
}

// Affiche : nom à montrer (SPEC § 421).
func (d Detectee) Affiche() string { return NomLisible(d.Source, d.Nom) }

// Cle : clé de la tâche (même forme que Tache.Cle).
func (d Detectee) Cle() string { return CleAgent(d.Machine, d.Source, d.Nom) }

// Detectees : dernières exécutions envoyées par les agents, par clé. Une
// seule lecture en échec : erreur et aucun résultat. Un relevé partiel serait
// faux (code illisible = 0 = « réussie », échéance illisible = pas de retard).
func Detectees(lire Lire) (map[string]*Detectee, error) {
	out := map[string]*Detectee{}
	var echec error // première lecture en échec : les suivantes ne sont pas faites
	prendre := func(nom string, f func(d *Detectee, v float64, e alertes.Echantillon)) {
		if echec != nil {
			return
		}
		ech, err := lire(nom)
		if err != nil {
			echec = fmt.Errorf("%s : %w", nom, err)
			return
		}
		for _, e := range ech {
			m, src, t := e.Etiquettes.Get("instance"), e.Etiquettes.Get("source"), e.Etiquettes.Get("tache")
			if m == "" || src == "" || t == "" {
				continue
			}
			k := CleAgent(m, src, t)
			d := out[k]
			if d == nil {
				d = &Detectee{Machine: m, Source: src, Nom: t}
				out[k] = d
			}
			if col := e.Etiquettes.Get("collecteur"); col == "" {
				d.Emetteur = m
			} else if d.Emetteur == "" {
				d.Emetteur = col
			}
			f(d, e.Valeur, e)
		}
	}
	date := func(v float64) time.Time {
		if v <= 0 {
			return time.Time{}
		}
		return time.Unix(int64(v), 0)
	}
	prendre("mirador_tache_fin_timestamp_seconds", func(d *Detectee, v float64, _ alertes.Echantillon) { d.Releve.Fin = date(v) })
	prendre("mirador_tache_debut_timestamp_seconds", func(d *Detectee, v float64, _ alertes.Echantillon) { d.Releve.Debut = date(v) })
	prendre("mirador_tache_prochaine_timestamp_seconds", func(d *Detectee, v float64, _ alertes.Echantillon) { d.Releve.Prochaine = date(v) })
	prendre("mirador_tache_code", func(d *Detectee, v float64, _ alertes.Echantillon) { d.Releve.Code = int(v) })
	prendre("mirador_tache_message", func(d *Detectee, _ float64, e alertes.Echantillon) { d.Releve.Message = e.Etiquettes.Get("message") })
	// Détail des sauvegardes Proxmox VE (SPEC § 89).
	prendre("mirador_tache_info", func(d *Detectee, _ float64, e alertes.Echantillon) {
		d.Releve.Stockage, d.Releve.Planning, d.Releve.Commentaire = e.Etiquettes.Get("stockage"), e.Etiquettes.Get("planning"), e.Etiquettes.Get("commentaire")
	})
	vms := map[string]map[string]*VMReleve{} // clé de tâche → vm → détail
	vm := func(d *Detectee, e alertes.Echantillon) *VMReleve {
		id := e.Etiquettes.Get("vm")
		if id == "" {
			return nil
		}
		k := d.Cle()
		if vms[k] == nil {
			vms[k] = map[string]*VMReleve{}
		}
		if vms[k][id] == nil {
			vms[k][id] = &VMReleve{ID: id}
		}
		return vms[k][id]
	}
	prendre("mirador_tache_vm", func(d *Detectee, v float64, e alertes.Echantillon) {
		if x := vm(d, e); x != nil {
			x.OK, x.Type, x.Nom = v == 1, e.Etiquettes.Get("type"), e.Etiquettes.Get("nom")
		}
	})
	prendre("mirador_tache_vm_duree_secondes", func(d *Detectee, v float64, e alertes.Echantillon) {
		if x := vm(d, e); x != nil {
			x.Duree = time.Duration(v) * time.Second
		}
	})
	prendre("mirador_tache_vm_octets", func(d *Detectee, v float64, e alertes.Echantillon) {
		if x := vm(d, e); x != nil {
			x.Octets = v
		}
	})
	prendre("mirador_tache_vm_envoye_octets", func(d *Detectee, v float64, e alertes.Echantillon) {
		if x := vm(d, e); x != nil {
			x.Envoye = v
		}
	})
	prendre("mirador_tache_vm_total_octets", func(d *Detectee, v float64, e alertes.Echantillon) {
		if x := vm(d, e); x != nil {
			x.Total = v
		}
	})
	prendre("mirador_tache_vm_message", func(d *Detectee, _ float64, e alertes.Echantillon) {
		if x := vm(d, e); x != nil {
			x.Message = e.Etiquettes.Get("message")
		}
	})
	type erreurRangee struct {
		rang  int
		texte string
	}
	erreurs := map[string][]erreurRangee{}
	prendre("mirador_tache_erreur", func(d *Detectee, _ float64, e alertes.Echantillon) {
		r, _ := strconv.Atoi(e.Etiquettes.Get("rang"))
		erreurs[d.Cle()] = append(erreurs[d.Cle()], erreurRangee{r, e.Etiquettes.Get("message")})
	})
	resumes := map[string][]erreurRangee{} // même tri par rang
	noms := map[string]map[int]string{}
	prendre("mirador_tache_resume", func(d *Detectee, _ float64, e alertes.Echantillon) {
		r, _ := strconv.Atoi(e.Etiquettes.Get("rang"))
		resumes[d.Cle()] = append(resumes[d.Cle()], erreurRangee{r, e.Etiquettes.Get("valeur")})
		if noms[d.Cle()] == nil {
			noms[d.Cle()] = map[int]string{}
		}
		noms[d.Cle()][r] = e.Etiquettes.Get("nom")
	})
	if echec != nil {
		return nil, echec
	}
	for k, l := range resumes {
		sort.Slice(l, func(i, j int) bool { return l[i].rang < l[j].rang })
		if d := out[k]; d != nil {
			for _, x := range l {
				d.Releve.Resume = append(d.Releve.Resume, InfoReleve{Nom: noms[k][x.rang], Valeur: x.texte})
			}
		}
	}
	for k, l := range erreurs {
		sort.Slice(l, func(i, j int) bool { return l[i].rang < l[j].rang })
		if d := out[k]; d != nil {
			for _, x := range l {
				d.Releve.Erreurs = append(d.Releve.Erreurs, x.texte)
			}
		}
	}
	for k, parVM := range vms {
		d := out[k]
		if d == nil {
			continue
		}
		for _, x := range parVM {
			d.Releve.VMs = append(d.Releve.VMs, *x)
		}
		sort.Slice(d.Releve.VMs, func(i, j int) bool {
			a, b := d.Releve.VMs[i], d.Releve.VMs[j]
			if a.OK != b.OK {
				return !a.OK // échecs d'abord
			}
			ia, ea := strconv.Atoi(a.ID)
			ib, eb := strconv.Atoi(b.ID)
			if ea == nil && eb == nil {
				return ia < ib
			}
			return a.ID < b.ID
		})
	}
	return out, nil
}

// AvecReleves : les tâches suivies, avec leur dernière exécution (ping :
// dans la base ; agent : dans les métriques).
func AvecReleves(ts []Tache, det map[string]*Detectee) []Tache {
	for i := range ts {
		if ts[i].Source != SourcePing {
			if d := det[ts[i].Cle]; d != nil {
				ts[i].Releve = d.Releve
			} else {
				ts[i].Releve = Releve{}
			}
		}
	}
	return ts
}

// AvecDernieres : une tâche sans relevé en ce moment (agent arrêté ou en
// mise à jour, collecteur redémarré, machine tout juste renommée) reprend sa
// dernière exécution notée dans la base. Avant, le retard était alors compté
// depuis le début du suivi : fausse alerte « Jamais reçue » pour une
// sauvegarde faite le matin même (revue du 21/12, SPEC § 274).
func AvecDernieres(ctx context.Context, db *sql.DB, ts []Tache) ([]Tache, error) {
	var cles []string
	for _, t := range ts {
		if t.Source != SourcePing && t.Releve.Fin.IsZero() {
			cles = append(cles, t.Cle)
		}
	}
	hist, err := Historiques(ctx, db, cles, 1)
	if err != nil {
		return ts, err
	}
	for i := range ts {
		t := &ts[i]
		if h := hist[t.Cle]; len(h) > 0 && t.Source != SourcePing && t.Releve.Fin.IsZero() {
			t.Releve.Debut, t.Releve.Fin, t.Releve.Code = h[0].Debut, h[0].Fin, h[0].Code
		}
	}
	return ts, nil
}

// SerieInterne : une série écrite par le serveur chaque minute.
type SerieInterne struct {
	Nom        string
	Valeur     float64
	Etiquettes []string // paires nom, valeur (instance comprise)
}

// InstanceServeur : machine des tâches ping sans machine liée.
const InstanceServeur = "mirador-server"

// Series : ce que les règles TacheEnEchec / TacheEnRetard lisent (SPEC § 80) :
//   - mirador_tache_suivie{instance,source,tache,gravite} = 1 ;
//   - mirador_tache_echeance_timestamp_seconds{…} : au-delà, en retard ;
//   - pour un ping : ses propres mirador_tache_fin / _code / _debut ;
//   - mirador_tache_anomalie{…,quoi} = 1 : durée anormale, taille en baisse
//     (SPEC § 95, règle TacheAnormale ; anomalies : clé → liste) ;
//   - mirador_tache_sauvegarde{instance,source,tache} = 1 : la tâche est une
//     sauvegarde (SPEC § 236, compteur du menu « Sauvegardes »).
func Series(ts []Tache, anomalies map[string][]Anomalie, mots []string) []SerieInterne {
	var out []SerieInterne
	for _, t := range ts {
		inst := t.Machine
		if inst == "" {
			inst = InstanceServeur
		}
		et := []string{"instance", inst, "source", t.Source, "tache", t.Nom, "gravite", t.Gravite}
		out = append(out, SerieInterne{Nom: "mirador_tache_suivie", Valeur: 1, Etiquettes: et})
		if EstSauvegarde(t, mots) {
			out = append(out, SerieInterne{Nom: "mirador_tache_sauvegarde", Valeur: 1, Etiquettes: et[:6]})
		}
		if e := Echeance(t, t.Releve); !e.IsZero() {
			out = append(out, SerieInterne{Nom: "mirador_tache_echeance_timestamp_seconds", Valeur: float64(e.Unix()), Etiquettes: et})
		}
		for _, a := range anomalies[t.Cle] {
			out = append(out, SerieInterne{Nom: "mirador_tache_anomalie", Valeur: 1, Etiquettes: append(append([]string{}, et[:6]...), "quoi", a.Court)})
		}
		if t.Source == SourcePing && !t.Releve.Fin.IsZero() {
			ep := et[:6]
			out = append(out, SerieInterne{Nom: "mirador_tache_fin_timestamp_seconds", Valeur: float64(t.Releve.Fin.Unix()), Etiquettes: ep},
				SerieInterne{Nom: "mirador_tache_code", Valeur: float64(t.Releve.Code), Etiquettes: ep})
			if !t.Releve.Debut.IsZero() {
				out = append(out, SerieInterne{Nom: "mirador_tache_debut_timestamp_seconds", Valeur: float64(t.Releve.Debut.Unix()), Etiquettes: ep})
			}
		}
	}
	return out
}
