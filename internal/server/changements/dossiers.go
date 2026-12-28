// SPDX-License-Identifier: GPL-3.0-or-later

package changements

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Dossiers suivis par l'assistant root (SPEC § 511 et 512) : ceux choisis par
// l'utilisateur, et ceux où sont cherchés les fichiers qui donnent les droits
// root (SUID).
//
// Un fichier n'est « ajouté » que si son dossier était déjà suivi au tour
// d'avant : choisir un dossier, ou mettre l'agent à jour, ne signale rien.
//
//	dos|machine|genre|dossier : dossier suivi
//	cho|machine|dossier|fichier : empreinte d'un fichier choisi
//	sui|machine|dossier|fichier : fichier SUID

// dossiers : ce qui a changé, et les clés à oublier après ce tour.
func (d *Detecteur) dossiers(lire func(string) []alertes.Echantillon, noter func(string, string) (string, bool), t time.Time) (evs []nouveau, oublier []string) {
	machines := map[string]bool{}
	for _, e := range lire(`max by (instance) (mirador_dossiers_lus)`) {
		if m := e.Etiquettes.Get("instance"); m != "" {
			machines[m] = true
		}
	}
	if len(machines) == 0 {
		return nil, nil
	}
	// Les fichiers d'abord : si une lecture échoue, rien n'est conclu.
	choisis := map[string]empreinteLue{}
	for _, e := range lire(`max by (instance, dossier, fichier, empreinte) (timestamp(mirador_fichier_choisi))`) {
		k := "cho|" + e.Etiquettes.Get("instance") + "|" + e.Etiquettes.Get("dossier") + "|" + e.Etiquettes.Get("fichier")
		if x, ok := choisis[k]; !ok || e.Valeur > x.t {
			choisis[k] = empreinteLue{e.Etiquettes.Get("empreinte"), e.Valeur}
		}
	}
	suid := map[string]bool{}
	for _, e := range lire(`max by (instance, dossier, fichier) (mirador_fichier_suid)`) {
		suid["sui|"+e.Etiquettes.Get("instance")+"|"+e.Etiquettes.Get("dossier")+"|"+e.Etiquettes.Get("fichier")] = true
	}
	// Dossiers lus à ce tour ; plein : l'agent y compte au moins un fichier.
	lus, plein, avaitChoisi, avaitSuid := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, e := range lire(`max by (instance, genre, dossier) (mirador_dossier_suivi)`) {
		if m := e.Etiquettes.Get("instance"); machines[m] { // jamais oublié sinon
			k := "dos|" + m + "|" + e.Etiquettes.Get("genre") + "|" + e.Etiquettes.Get("dossier")
			lus[k], plein[k] = true, e.Valeur > 0
		}
	}
	// Chemin choisi qui n'existe pas : suivi quand même, vide. L'effacer se voit
	// donc, et le voir arriver aussi. Autre raison (trop gros…) : plus suivi.
	ecartes := map[string]bool{}
	for _, e := range lire(`max by (instance, dossier, raison) (mirador_dossier_ecarte)`) {
		if m := e.Etiquettes.Get("instance"); machines[m] {
			k := "dos|" + m + "|choisi|" + e.Etiquettes.Get("dossier")
			if e.Etiquettes.Get("raison") == "absent" {
				lus[k] = true
			} else if !lus[k] {
				ecartes[k] = true
			}
		}
	}
	cleDossier := func(k string) (dossier, machine, fichier string) { // de « cho|m|d|f » à « dos|m|choisi|d »
		p := strings.SplitN(k, "|", 4)
		if len(p) < 4 {
			return "", "", ""
		}
		return "dos|" + p[1] + "|" + map[string]string{"cho": "choisi", "sui": "suid"}[p[0]] + "|" + p[2], p[1], p[3]
	}
	for k := range choisis {
		x, _, _ := cleDossier(k)
		avaitChoisi[x] = true
	}
	for k := range suid {
		x, _, _ := cleDossier(k)
		avaitSuid[x] = true
	}
	for k := range lus {
		if plein[k] && !avaitChoisi[k] && !avaitSuid[k] {
			delete(lus, k) // les fichiers n'ont pas pu être lus : on attend
			continue
		}
		noter(k, "1")
	}
	par := map[string][]string{} // dossier choisi → phrases
	for k, x := range choisis {
		dossier, _, fichier := cleDossier(k)
		if !lus[dossier] || x.empreinte == "" {
			continue
		}
		_, dejaVu := d.etat[k]
		avant, _ := noter(k, x.empreinte)
		switch {
		case !dejaVu && d.etat[dossier] == "1":
			par[dossier] = append(par[dossier], "Fichier ajouté : "+fichier)
		case dejaVu && avant != x.empreinte:
			par[dossier] = append(par[dossier], "Fichier modifié : "+fichier)
		}
	}
	for k := range suid {
		dossier, machine, fichier := cleDossier(k)
		if !lus[dossier] {
			continue
		}
		_, dejaVu := d.etat[k]
		noter(k, "1")
		if !dejaVu && d.etat[dossier] == "1" {
			evs = append(evs, nouveau{Changement: Changement{Machine: machine, Le: t, Type: Suid, Detail: "Nouveau fichier avec les droits root : " + fichier}})
		}
	}
	// Ce qui n'est plus là. Dossier plus suivi (retiré des réglages, devenu
	// trop gros…) : oublié sans rien dire.
	for k := range d.etat {
		p := strings.SplitN(k, "|", 3)
		if len(p) < 3 || !machines[p[1]] {
			continue
		}
		switch p[0] {
		case "dos":
			if !lus[k] && !plein[k] {
				oublier = append(oublier, k)
				if ecartes[k] { // rempli exprès pour ne plus être vu ?
					evs = append(evs, nouveau{Changement: Changement{Machine: p[1], Le: t, Type: Fichier, Detail: "Dossier plus surveillé : " + strings.TrimPrefix(p[2], "choisi|")}})
				}
			}
		case "cho", "sui":
			dossier, _, fichier := cleDossier(k)
			_, vu := choisis[k]
			if vu || suid[k] || plein[dossier] && !lus[dossier] {
				continue
			}
			oublier = append(oublier, k)
			if p[0] == "cho" && lus[dossier] {
				par[dossier] = append(par[dossier], "Fichier supprimé : "+fichier)
			}
		}
	}
	for dossier, l := range par {
		p := strings.SplitN(dossier, "|", 4) // « dos|machine|choisi|dossier »
		if len(l) > maxFichiersDits {
			l = []string{strconv.Itoa(len(l)) + " fichiers changés dans " + p[3]}
		}
		slices.Sort(l)
		for _, x := range l {
			evs = append(evs, nouveau{Changement: Changement{Machine: p[1], Le: t, Type: Fichier, Detail: x}})
		}
	}
	return evs, oublier
}

// maxFichiersDits : au-delà, un site mis à jour ou un logiciel installé ne
// donne qu'une phrase, et pas une alerte par fichier.
const maxFichiersDits = 10

// comptesEtMotsDePasse : fichiers qui changent à chaque compte créé ou mot de
// passe changé, déjà signalés par les logs.
func comptesEtMotsDePasse(chemin string) bool {
	return chemin == "/etc/passwd" || chemin == "/etc/group" || chemin == "/etc/shadow"
}

// fichierSysteme : suivi depuis le § 511 seulement ; un assistant mis à jour
// les découvre tous d'un coup.
func fichierSysteme(chemin string) bool {
	for _, p := range []string{"/etc/passwd", "/etc/group", "/etc/shadow", "/etc/environment", "/etc/profile", "/etc/bash", "/etc/zsh", "/etc/pam.d/", "/root/."} {
		if strings.HasPrefix(chemin, p) && !strings.Contains(chemin, "/.ssh/") {
			return true
		}
	}
	return false
}
