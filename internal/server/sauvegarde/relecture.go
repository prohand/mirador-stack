// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"mirador-stack/internal/server/base"
)

// Relecture (SPEC § 520) : une fois par semaine, la dernière archive locale est
// déchiffrée et relue en entier, puis sa base est ouverte et contrôlée. Une
// sauvegarde qui ne se relit pas ne sert à rien le jour de la panne.

const (
	cleRelecture     = "sauvegarde_relecture"
	rythmeRelecture  = 7 * 24 * time.Hour
	attenteRelecture = 26 * time.Hour // sinon : juste après la prochaine sauvegarde
	repriseRelecture = time.Hour      // relecture empêchée (disque plein…) : nouvel essai
	dureeMaxRelire   = 30 * time.Minute

	prefixeVerification = ".verification-"
)

// Relecture : résultat de la dernière.
type Relecture struct {
	Le      int64  `json:"le"`
	Archive string `json:"archive"`
	Erreur  string `json:"erreur,omitempty"` // vide : archive bonne
}

// errTravail : le disque du serveur est en cause, pas l'archive.
var errTravail = errors.New("fichier de travail impossible à écrire")

// LireRelecture : ok faux si aucune n'a encore été faite.
func LireRelecture(ctx context.Context, db *sql.DB) (r Relecture, ok bool, err error) {
	var v string
	err = db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleRelecture).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	if json.Unmarshal([]byte(v), &r) != nil {
		return Relecture{}, false, nil // à refaire
	}
	return r, true, nil
}

// relireSiDue : apresSauvegarde, une archive vient d'être faite. Une archive
// abîmée est relue dès qu'il y en a une plus récente : l'alerte se ferme toute
// seule à la prochaine bonne sauvegarde.
func (p *Planificateur) relireSiDue(ctx context.Context, apresSauvegarde bool) error {
	t := p.Maintenant()
	if t.Before(p.pasAvant) {
		return nil
	}
	avant, fait, err := LireRelecture(ctx, p.Sources.DB)
	if err != nil {
		return err
	}
	age := t.Sub(time.Unix(avant.Le, 0))
	if fait && avant.Erreur == "" && age >= 0 && age < rythmeRelecture {
		return nil
	}
	l, err := Lister(DossierArchives(p.Sources.Dossier))
	if err != nil || len(l) == 0 {
		return err
	}
	a := l[0]
	if fait && avant.Erreur != "" && a.Nom == avant.Archive {
		return nil
	}
	if !apresSauvegarde && t.Sub(a.Date) < attenteRelecture && (!fait || avant.Erreur == "") {
		return nil // la prochaine sauvegarde n'est pas loin
	}
	ctxR, fin := context.WithTimeout(ctx, dureeMaxRelire)
	defer fin()
	err = Relire(ctxR, a.Chemin, p.Cle, p.Sources.Dossier)
	if err != nil && (errors.Is(err, errTravail) || ctxR.Err() != nil) {
		p.pasAvant = t.Add(repriseRelecture)
		return fmt.Errorf("relecture de %s remise à plus tard : %w", a.Nom, err)
	}
	r := Relecture{Le: t.Unix(), Archive: a.Nom}
	if err != nil {
		r.Erreur = tronquer(err.Error(), 300)
		p.Journal.Error("sauvegarde illisible", "archive", a.Nom, "erreur", err)
	} else {
		p.Journal.Info("sauvegarde relue : bonne", "archive", a.Nom, "duree", p.Maintenant().Sub(t).Round(time.Second).String())
	}
	brut, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = p.Sources.DB.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleRelecture, string(brut), t.Unix())
	p.prevenir()
	return err
}

// Relire contrôle une archive en entier. Seule la base est écrite sur le
// disque, le temps du contrôle ; métriques et logs ne font que passer.
func Relire(ctx context.Context, chemin string, cle []byte, dossier string) error {
	if err := VerifierPlace(dossier); err != nil {
		return errors.Join(errTravail, err)
	}
	f, err := os.Open(chemin) // #nosec G304 -- archive de la liste de mirador
	if err != nil {
		return errors.Join(errTravail, err)
	}
	defer f.Close()
	return relireFlux(ctx, f, cle, dossier)
}

// relireFlux : contrôle ce qui sort de f (archive locale ou copie distante).
func relireFlux(ctx context.Context, f io.Reader, cle []byte, dossier string) error {
	travail, err := os.MkdirTemp(dossier, prefixeVerification)
	if err != nil {
		return errors.Join(errTravail, err)
	}
	defer os.RemoveAll(travail)
	const nomBase = "base/mirador.db"
	man, err := lireArchiveVers(lecteurCtx{ctx, f}, cle, TailleMaxRestauration, func(nom string) (io.WriteCloser, error) {
		if nom != nomBase {
			return nil, nil
		}
		return creerDans(travail, nom)
	})
	if err != nil {
		return err
	}
	if man.Schema > base.VersionAttendue() {
		return fmt.Errorf("base en version %d, ce serveur gère %d", man.Schema, base.VersionAttendue())
	}
	copie := filepath.Join(travail, filepath.FromSlash(nomBase))
	if _, err := os.Stat(copie); err != nil {
		return errors.New("base absente de l'archive")
	}
	return base.Controler(ctx, copie)
}
