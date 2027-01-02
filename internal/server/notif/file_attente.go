// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"fmt"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Vidage de la file d'attente (revue du 25/12).
//
// Avant, le premier message refusé arrêtait tout : un seul message que le
// canal n'accepte jamais (trop long, caractère interdit…) bloquait les
// suivants pour toujours, et ses essais toutes les 5 s faisaient passer le
// canal pour « en panne » puis « revenu », en boucle. Maintenant :
//   - un échec fait essayer le message suivant jamais essayé ; deux échecs de
//     suite arrêtent le tour (canal sans doute en panne) ;
//   - un message refusé alors que d'autres passent est essayé de moins en
//     moins souvent, puis abandonné après RefusMax refus (une demi-heure au
//     moins), et c'est écrit dans l'historique des envois ;
//   - une panne générale n'abandonne rien : seul compte un refus d'un canal
//     qui a pris un autre message depuis le refus d'avant.

const (
	// RefusMax : refus d'un message par des canaux qui marchent, avant de
	// l'abandonner.
	RefusMax = 6
	// Un message refusé attend 1 min, 2 min, 4 min… avant le prochain essai.
	attenteRefusMin = time.Minute
	attenteRefusMax = 15 * time.Minute
	// messagesParTour : envois au plus par tour (5 s).
	messagesParTour = 20
	// Rien ne passe depuis 30 s : essais espacés, jusqu'à un par minute.
	toursSansPause = 6
	pauseFileMax   = time.Minute
)

// essaiFile : essais ratés d'un message de la file. En mémoire seulement : un
// redémarrage recommence le compte (au pire, l'abandon vient plus tard).
type essaiFile struct {
	bloques  int              // ratés pendant qu'un des canaux essayés prenait d'autres messages
	refus    int              // ratés alors que tous les canaux essayés en prenaient
	parti    bool             // envoyé, mais pas encore retiré de la base (écriture refusée)
	reussis  map[string]int64 // envois réussis de chaque canal essayé, au dernier échec
	prochain time.Time        // pas d'essai avant
}

// viderFile renvoie les messages en attente (20 par tour au plus), dans
// l'ordre, avec leur heure d'origine.
func (p *Postier) viderFile(ctx context.Context) {
	t := p.opt.Maintenant()
	if t.Before(p.fileProchain) {
		return
	}
	ids, err := p.idsFile(ctx)
	if err != nil {
		p.opt.Journal.Error("file d'attente des notifications", "erreur", err)
		return
	}
	restants := map[int64]*essaiFile{}
	var aEssayer []int64
	for _, id := range ids {
		x := p.essaisFile[id]
		if x != nil && x.parti {
			// Déjà envoyé : seule la suppression est refaite. Avant, un disque
			// plein renvoyait le même message toutes les 5 s (SPEC § 625).
			if p.retirerFile(ctx, id) != nil {
				restants[id] = x
			}
			continue
		}
		if x != nil {
			restants[id] = x
			if t.Before(x.prochain) {
				continue
			}
		}
		aEssayer = append(aEssayer, id)
	}
	p.essaisFile = restants // les messages partis sont oubliés (table bornée par MaxFile)

	envoyes, echecs := 0, 0 // échecs : de suite
	for n := 0; n < messagesParTour && echecs < 2 && ctx.Err() == nil; n++ {
		i := 0
		if echecs > 0 { // après un échec : un message jamais essayé
			for i < len(aEssayer) && p.essaisFile[aEssayer[i]] != nil {
				i++
			}
		}
		if i >= len(aEssayer) {
			break
		}
		id := aEssayer[i]
		aEssayer = append(aEssayer[:i:i], aEssayer[i+1:]...)
		m, err := p.lireFile(ctx, id)
		if err != nil {
			p.opt.Journal.Error("file d'attente des notifications", "erreur", err)
			return
		}
		if m == nil {
			continue // illisible ou sans objet : déjà retiré
		}
		// Un seul échec est compté pour l'état du canal, pas un par essai.
		envoye, essayes := p.essayer(ctx, m, false, p.essaisFile[id] == nil)
		if !envoye {
			echecs++
			p.noterRefus(ctx, id, m, essayes, t)
			continue
		}
		envoyes, echecs = envoyes+1, 0
		delete(p.essaisFile, id)
		if err := p.retirerFile(ctx, id); err != nil {
			p.essaisFile[id] = &essaiFile{parti: true}
			p.opt.Journal.Error("file d'attente des notifications : message envoyé, mais pas retiré (nouvel essai plus tard)", "erreur", err)
			return
		}
	}
	if envoyes > 0 || echecs == 0 {
		p.fileRates, p.fileProchain = 0, time.Time{}
	} else if p.fileRates++; p.fileRates >= toursSansPause {
		p.fileProchain = t.Add(min(5*time.Second<<min(p.fileRates-toursSansPause+1, 8), pauseFileMax))
	}
}

// noterRefus : un essai raté. Le message est abandonné si les canaux qui le
// refusent en ont pris d'autres entre deux refus, RefusMax fois.
func (p *Postier) noterRefus(ctx context.Context, id int64, m *Message, essayes []string, t time.Time) {
	x := p.essaisFile[id]
	avant := x
	if x == nil {
		x = &essaiFile{}
		p.essaisFile[id] = x
	}
	reussis, un, tous := map[string]int64{}, false, len(essayes) > 0
	p.mu.Lock()
	for _, nom := range essayes {
		reussis[nom] = p.reussis[nom]
		autres := avant != nil && reussis[nom] > avant.reussis[nom]
		un, tous = un || autres, tous && autres
	}
	p.mu.Unlock()
	x.reussis = reussis
	if avant == nil || !un {
		return // premier échec, ou panne générale : rien n'est compté
	}
	x.prochain = t.Add(min(attenteRefusMin<<min(x.bloques, 8), attenteRefusMax))
	x.bloques++
	if !tous {
		return // un des canaux est peut-être en panne : il le prendra au retour
	}
	if x.refus++; x.refus < RefusMax {
		return
	}
	p.opt.Journal.Warn("message de la file d'attente abandonné : refusé alors que d'autres passent", "groupe", m.groupeMontre(), "refus", x.refus)
	p.abandonner(ctx, id, m, fmt.Sprintf("message abandonné : refusé %d fois alors que d'autres passaient", x.refus))
}

// abandonner : message retiré de la file, noté dans l'historique des envois.
func (p *Postier) abandonner(ctx context.Context, id int64, m *Message, raison string) {
	if err := p.retirerFile(ctx, id); err != nil {
		p.opt.Journal.Error("file d'attente des notifications", "erreur", err)
		return
	}
	delete(p.essaisFile, id)
	p.mu.Lock()
	r := p.reglages
	p.mu.Unlock()
	loc, _ := time.LoadLocation(r.Fuseau)
	if err := NoterEnvoi(ctx, p.opt.DB, Envoi{Le: p.opt.Maintenant(), Canal: "file", Groupe: m.groupeMontre(), Gravite: m.Gravite, Type: m.Type,
		Nb: m.Nb(), Statut: "echec", Erreur: raison, Texte: Texte(m, r.mise(loc, r.Canaux.Principal))}); err != nil {
		p.opt.Journal.Error("historique des envois", "erreur", err)
	}
}

func (p *Postier) idsFile(ctx context.Context) (ids []int64, err error) {
	rows, err := p.opt.DB.QueryContext(ctx, `SELECT id FROM file_notifications ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (p *Postier) retirerFile(ctx context.Context, id int64) error {
	_, err := p.opt.DB.ExecContext(ctx, `DELETE FROM file_notifications WHERE id = ?`, id)
	return err
}

// lireFile : le message id de la file ; nil s'il n'y a plus rien à envoyer
// (message illisible, escalade devenue inutile) : il est retiré.
func (p *Postier) lireFile(ctx context.Context, id int64) (*Message, error) {
	var le int64
	var brut string
	if err := p.opt.DB.QueryRowContext(ctx, `SELECT cree_le, message FROM file_notifications WHERE id = ?`, id).Scan(&le, &brut); err != nil {
		return nil, err
	}
	m, err := lireEnFile([]byte(brut))
	if err != nil {
		p.opt.Journal.Warn("message de la file d'attente illisible : retiré", "erreur", err)
		p.abandonner(ctx, id, &Message{Le: depuisMs(le), Groupe: "file", Gravite: alertes.Info, Type: "file"},
			"message de la file d'attente illisible : retiré")
		return nil, nil
	}
	m.EnFileDepuis = depuisMs(le)
	if m.SecoursSeul && !p.escaladeUtile(ctx, m) {
		p.opt.Journal.Info("escalade en attente retirée : alerte finie ou prise en charge", "groupe", m.groupeMontre())
		return nil, p.retirerFile(ctx, id)
	}
	return m, nil
}

// escaladeUtile : une escalade gardée pour le canal de secours n'est renvoyée
// que si une de ses alertes est encore en cours et sans prise en charge (la
// fin n'est annoncée que sur le canal principal).
func (p *Postier) escaladeUtile(ctx context.Context, m *Message) bool {
	p.mu.Lock()
	c := p.reglages.Canaux
	p.mu.Unlock()
	if c.Secours == "" || c.Secours == c.Principal {
		return false // plus de canal de secours : le principal l'a déjà reçue
	}
	for _, a := range m.Actives {
		x, err := alertes.LireAlerte(ctx, p.opt.DB, a.ID)
		if err != nil || (x.Etat == alertes.Active && x.AcquitteePar == "") {
			return true
		}
	}
	return false
}
