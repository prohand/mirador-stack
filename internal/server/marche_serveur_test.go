// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mirador-stack/internal/server/config"
	"mirador-stack/internal/server/marche"
)

// Un arrêt propre est noté ; un arrêt net se voit au démarrage suivant
// (SPEC § 553).
func TestMarcheDuServeur(t *testing.T) {
	dir := t.TempDir()
	cle := filepath.Join(dir, "cle")
	if err := os.WriteFile(cle, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaut()
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "donnees"), cle
	un := func() (*marche.Arret, []marche.Arret) {
		t.Helper()
		cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
		s, err := Demarrer(t.Context(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		l := s.arrets()
		s.Arreter()
		if len(l) == 0 {
			return nil, nil
		}
		return &l[0], l
	}
	if a, _ := un(); a != nil {
		t.Fatalf("premier démarrage : %+v", a)
	}
	if a, _ := un(); a == nil || a.Cause != marche.Demande {
		t.Fatalf("arrêt propre : %+v", a)
	}
	// Comme si le programme avait été tué : pas d'heure d'arrêt.
	f := filepath.Join(cfg.Donnees, "marche.json")
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	var e map[string]any
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	delete(e, "arrete")
	b, _ = json.Marshal(e)
	if err := os.WriteFile(f, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if a, l := un(); a == nil || a.Cause != marche.Inconnu || len(l) != 2 {
		t.Fatalf("arrêt net : %+v %+v", a, l)
	}
}

// Travaux lancés à part, laissés sans protection exprès : une erreur au
// milieu d'une écriture du stockage doit arrêter le serveur, pas continuer
// sur des données à moitié écrites ; les autres n'attendent qu'une fin.
var sansGardien = map[string]string{
	"serveur.go":                      "tâches de fond : passent par gardien.Tourner ; écoutes HTTP",
	"sondes_serveur.go":               "passe par gardien.Tourner",
	"stockage/journaux/journaux.go":   "moteur de stockage",
	"stockage/journaux/effacer.go":    "moteur de stockage",
	"stockage/metriques/metriques.go": "moteur de stockage",
	"admin.go":                        "écoute HTTP",
	"web/web.go":                      "écoutes HTTP",
}

// TestTravauxProteges : une erreur dans un « go func » arrête tout le
// serveur. Chaque nouveau travail lancé à part commence donc par
// « defer gardien.Rattraper(…) » (SPEC § 552).
func TestTravauxProteges(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		if _, ok := sansGardien[filepath.ToSlash(p)]; ok {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			var corps ast.Expr
			switch x := n.(type) {
			case *ast.GoStmt:
				corps = x.Call.Fun
			case *ast.CallExpr: // wg.Go(func() { … })
				s, ok := x.Fun.(*ast.SelectorExpr)
				if !ok || s.Sel.Name != "Go" || len(x.Args) != 1 {
					return true
				}
				corps = x.Args[0]
			default:
				return true
			}
			if !protege(corps) {
				t.Errorf("%s : travail lancé sans gardien.Rattraper", fset.Position(n.Pos()))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func protege(e ast.Expr) bool {
	f, ok := e.(*ast.FuncLit)
	if !ok {
		return false
	}
	trouve := false
	ast.Inspect(f.Body, func(n ast.Node) bool {
		if d, ok := n.(*ast.DeferStmt); ok {
			if x, ok := d.Call.Fun.(*ast.SelectorExpr); ok && strings.HasPrefix(x.Sel.Name, "Rattraper") {
				trouve = true
			}
		}
		return !trouve
	})
	return trouve
}
