// SPDX-License-Identifier: GPL-3.0-or-later

package rapportsmail

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

// pieges : petits envois qui prenaient des centaines de mégaoctets (SPEC § 625).
func pieges() map[string]func() []byte {
	long := func(debut, motif, fin string, n int) []byte {
		return []byte(debut + strings.Repeat(motif, (n-len(debut)-len(fin))/len(motif)) + fin)
	}
	num := func(debut, motif, fin string, n int) []byte {
		b := bytes.NewBufferString(debut)
		for i := 0; b.Len() < n; i++ {
			fmt.Fprintf(b, motif, i)
		}
		b.WriteString(fin)
		return b.Bytes()
	}
	dossier := func(nb int) []byte { // zip : rien que des noms, sans contenu
		var o bytes.Buffer
		z := zip.NewWriter(&o)
		for range nb {
			_, _ = z.CreateHeader(&zip.FileHeader{Name: "a"})
		}
		_ = z.Close()
		return o.Bytes()
	}
	const reste = tailleClaire - 1000
	return map[string]func() []byte{
		"attributs":               func() []byte { return gz(long("<feedback ", `a="" `, "></feedback>", reste)) },
		"attributs nus":           func() []byte { return gz(long("<feedback ", "a ", "></feedback>", reste)) },
		"attributs, « > » dedans": func() []byte { return gz(long("<feedback ", `a=">" `, "></feedback>", reste)) },
		"attributs répartis": func() []byte {
			return gz(long("<feedback>", "<a "+strings.Repeat("a ", 30_000)+">", "</feedback>", reste))
		},
		"espaces de noms": func() []byte {
			return gz(num("<feedback>", `<a xmlns:a="" xmlns:b="%d" xmlns:c="" xmlns:d="">`, "</feedback>", reste))
		},
		"commentaire": func() []byte { return gz(long("<feedback><!--", "> ", "--></feedback>", reste)) },
		"CDATA":       func() []byte { return gz(long("<feedback><![CDATA[", "> ", "]]></feedback>", reste)) },
		"instruction": func() []byte { return gz(long("<?a ", "> ", "?><feedback/>", reste)) },
		"déclaration": func() []byte { return gz(long("<!DOCTYPE a [", `">" `, "]><feedback/>", reste)) },
		"texte": func() []byte {
			return gz(long("<feedback><report_metadata><org_name>", "&lt;", "</org_name></report_metadata></feedback>", reste))
		},
		"en-têtes du mail": func() []byte { return num("", "a%d:\n", "\n x", TailleMax-100) },
		"type du mail": func() []byte {
			return num("Content-Type: multipart/mixed; boundary=b", ";a%d=1", "\n\n x", TailleMax-100)
		},
		"type d'une partie": func() []byte {
			return num("Content-Type: multipart/mixed; boundary=b\n\n--b\nContent-Type: multipart/mixed; boundary=c", ";a%d=1", "\n\n x", TailleMax-100)
		},
		"parties vides": func() []byte {
			return long("Content-Type: multipart/mixed; boundary=b\n\n", "--b\n\n\n", "--b--\n", TailleMax-100)
		},
		"messages en poupées": func() []byte { // un message dans un message
			b := bytes.Repeat([]byte("x"), 9<<20)
			for range profondeur {
				b = append([]byte("Content-Type: multipart/mixed; boundary=b\n\n--b\nContent-Type: message/rfc822\n\n"), b...)
			}
			return b
		},
		"zip sans contenu": func() []byte { return gz(dossier(200_000)) },
	}
}

func TestBornes(t *testing.T) {
	for nom, f := range pieges() {
		b := f()
		var avant, apres runtime.MemStats
		runtime.ReadMemStats(&avant)
		debut := time.Now()
		l, err := Fichier(b)
		runtime.ReadMemStats(&apres)
		mo := (apres.TotalAlloc - avant.TotalAlloc) >> 20
		t.Logf("%s : %d octets reçus, %d Mo, %v, %v", nom, len(b), mo, time.Since(debut).Round(time.Millisecond), err)
		// Mémoire demandée en tout, pas le pic : 60 Mo au plus dans le vrai
		// programme, 103 sous le détecteur d'accès concurrents de la CI (-race),
		// 500 à 1 000 avant la correction.
		if err == nil || mo > 150 || time.Since(debut) > 5*time.Second {
			t.Errorf("%s : %d rapports, %d Mo", nom, len(l), mo)
		}
	}
}

// TestPicPiege : un piège seul, pour lire le pic de mémoire du programme
// (PIEGE=attributs GOMEMLIMIT=230MiB GOGC=50 go test -run TestPicPiege -v).
func TestPicPiege(t *testing.T) {
	nom := os.Getenv("PIEGE")
	if nom == "" {
		nom = "commentaire"
	}
	f := pieges()[nom]
	if f == nil {
		t.Fatal("piège inconnu", nom)
	}
	b := bytes.Clone(f())
	debug.FreeOSMemory()
	_ = os.WriteFile("/proc/self/clear_refs", []byte("5"), 0) // remet le pic à zéro (Linux)
	_, err := Fichier(b)
	s, _ := os.ReadFile("/proc/self/status")
	for l := range strings.Lines(string(s)) {
		if strings.HasPrefix(l, "VmHWM") {
			t.Log(nom, ":", len(b), "octets reçus,", strings.Join(strings.Fields(l), " "), err)
		}
	}
}

// Rapports honnêtes, avec ce que les limites regardent : tout passe.
func TestBornesHonnetes(t *testing.T) {
	x := exemple(t, "dmarc.xml")
	avec := func(s string) []byte { return bytes.Replace(x, []byte("<feedback>"), []byte(s), 1) }
	plein := string(x[:bytes.LastIndex(x, []byte("</feedback>"))]) + strings.Repeat(
		"\n <record><row><source_ip>192.0.2.1</source_ip><count>1</count><policy_evaluated><disposition>none</disposition></policy_evaluated></row></record>", 4000) + "</feedback>"
	entetes := []byte("Received: from a.example by b.example; Fri, 25 Dec 2026 00:00:00 +0000\r\n" + strings.Repeat("X-Trace: "+strings.Repeat("a", 900)+"\r\n", 100) + string(courrier(gz(x))))
	for nom, b := range map[string][]byte{
		"attributs":      avec(`<!-- > --><feedback xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:noNamespaceSchemaLocation="a>b">`),
		"beaucoup":       []byte(plein),
		"longs en-têtes": entetes,
		"base64":         []byte("Content-Transfer-Encoding: base64\n\n" + base64.StdEncoding.EncodeToString(x)),
	} {
		if l, err := Fichier(b); err != nil || len(l) != 1 || l[0].Domaine != "example.org" || nom == "beaucoup" && len(l[0].Sources) != 4002 {
			t.Errorf("%s : %d rapport(s), %v", nom, len(l), err)
		}
	}
}
