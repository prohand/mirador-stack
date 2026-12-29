// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"mirador-stack/internal/majserveur"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/direct"
	"mirador-stack/internal/server/flotte"
)

// Page Conteneurs en direct (SPEC § 526) : processeur et mémoire chaque
// seconde, seulement tant que la page est ouverte et visible. Les chiffres
// restent en mémoire, rien n'est écrit. Pages, durée et places : comme
// « Bande passante » en direct.

const cheminConteneursDirect = "/containers/live"

// saitDirectConteneurs : agent assez récent. Une version de travail (« dev »)
// est la plus récente.
func saitDirectConteneurs(m flotte.InfoMachine) bool {
	return m.Statut == "approuvee" && m.Type == "agent" && flotte.ACapacite(m.Capacites, protocole.CapaciteDirect) &&
		(m.Version == "dev" || majserveur.ValiderVersion(m.Version) == nil && majserveur.Comparer(m.Version, protocole.VersionDirectConteneurs) >= 0)
}

// conteneurVu : ce que la page reçoit pour un conteneur. Nombres seuls : la
// page les écrit dans sa langue.
type conteneurVu [3]any // nom, processeur (% d'un cœur), mémoire (octets)

type machineVue struct {
	M string        `json:"m"`
	C []conteneurVu `json:"c"`
}

func (c *Console) fluxConteneurs(q *req) {
	if c.opt.Direct == nil {
		http.Error(q.w, q.T("introuvable"), http.StatusNotFound)
		return
	}
	ms, err := c.machines(q.r.Context())
	if err != nil {
		http.Error(q.w, q.T("machines illisibles"), http.StatusServiceUnavailable)
		return
	}
	// Machines choisies par la page (« ?m= » répété), revérifiées ici.
	voulues := map[string]bool{}
	for _, n := range q.r.URL.Query()["m"] {
		voulues[n] = true
	}
	var noms []string
	var ids []int64
	for _, m := range ms {
		if voulues[m.Nom] && saitDirectConteneurs(m) && len(ids) < direct.MaxMachinesReseau {
			noms, ids = append(noms, m.Nom), append(ids, m.ID)
		}
	}
	if len(ids) == 0 {
		http.Error(q.w, q.T("aucune machine en direct"), http.StatusConflict)
		return
	}
	liberer, ok := placeFlux(q, c.placesDirect)
	if !ok {
		return
	}
	defer liberer()
	a, ok := c.opt.Direct.AbonnerConteneurs(ids)
	if !ok {
		http.Error(q.w, q.T("trop de pages en direct"), http.StatusTooManyRequests)
		return
	}
	defer c.opt.Direct.Desabonner(a)
	h := q.w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(q.w)
	ecrire := func(s string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(delaiEcritFlux))
		if _, err := io.WriteString(q.w, s); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	q.w.WriteHeader(http.StatusOK)
	if !ecrire(": \n\n") {
		return
	}
	fin := time.NewTimer(dureeMaxDirect)
	defer fin.Stop()
	seconde := time.NewTicker(time.Second)
	defer seconde.Stop()
	valable := c.gardeFlux(q)
	dernier := make([]int64, len(ids))
	silence := 0
	for {
		if !valable() {
			ecrire("event: fin\ndata: session\n\n")
			return
		}
		select {
		case <-q.r.Context().Done():
			return
		case <-fin.C:
			ecrire("event: fin\ndata: duree\n\n")
			return
		case <-seconde.C:
		}
		var l []machineVue
		for i, id := range ids {
			cs, le := c.opt.Direct.Conteneurs(id)
			if le <= dernier[i] || c.maintenant().UnixMilli()-le > 5000 {
				continue
			}
			dernier[i] = le
			v := machineVue{M: noms[i]}
			for _, x := range cs {
				v.C = append(v.C, conteneurVu{x.Nom, x.CPU, x.Memoire})
			}
			l = append(l, v)
		}
		if len(l) > 0 {
			silence = 0
			b, _ := json.Marshal(l)
			if !ecrire("event: point\ndata: " + string(b) + "\n\n") {
				return
			}
		} else if silence++; silence >= int(battementFlux/time.Second) {
			silence = 0
			if !ecrire(": \n\n") {
				return
			}
		}
	}
}
