// SPDX-License-Identifier: GPL-3.0-or-later

package majserveur

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// dockerPlein : le disque se remplit pendant la copie d'un fichier.
type dockerPlein struct {
	*dockerSimule
	fichier string
}

func (d dockerPlein) Lancer(ctx context.Context, args ...string) (string, error) {
	if args[0] == "cp" && strings.HasSuffix(args[2], ":"+d.fichier) {
		_ = os.WriteFile(args[3], []byte("moitié"), 0o600)
		return "", errors.New("docker cp : exit status 1 : no space left on device")
	}
	return d.dockerSimule.Lancer(ctx, args...)
}

// Copie ratée (base ou -wal) : mise à jour abandonnée et copie partielle
// effacée (revue du 22/12, SPEC § 285).
func TestCopieBasePartielleEffacee(t *testing.T) {
	for _, suf := range []string{"", "-wal"} {
		b := nouveauBanc(t)
		b.h.Docker = dockerPlein{b.d, b.h.R.FichierBase + suf}
		b.publier(t, "0.6.0")
		b.demander(t, "0.6.0")
		if err := b.h.Appliquer(context.Background()); err == nil {
			t.Fatalf("%q : copie ratée acceptée", suf)
		}
		es, _ := os.ReadDir(b.h.R.DossierSauvegardes)
		for _, e := range es {
			if strings.HasPrefix(e.Name(), "avant-") {
				t.Errorf("%q : copie partielle gardée : %s", suf, e.Name())
			}
		}
	}
}
