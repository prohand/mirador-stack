// SPDX-License-Identifier: GPL-3.0-or-later

package nompbs

import "testing"

func TestTache(t *testing.T) {
	for nom, attendu := range map[string]string{
		`syncjob \x2d:local:next\x2doffsite::s\x2d1a2b3c4d\x2d5e6f`:        "syncjob local → next-offsite",
		`syncjob \x2d:local:next\x2doffsite:prod\x2fweb:s\x2d1a2b`:         "syncjob local → next-offsite/prod/web",
		`syncjob pbs\x2ddistant:store1:s3\x2doffsite::s\x2d1a2b3c4d\x2d5e`: "syncjob pbs-distant/store1 ↔ s3-offsite",
		"syncjob distant:store1:s-1":                                       "syncjob distant:store1:s-1", // autre forme : seulement décodé
		`verificationjob next\x2doffsite:v\x2d1a44`:                        "verificationjob next-offsite:v-1a44",
		`backup s3\x2doffsite:vm-300`:                                      "backup s3-offsite:vm-300",
		"garbage_collection store1":                                        "garbage_collection store1",
		`backup a\x0ab`:                                                    `backup a\x0ab`,         // retour à la ligne : jamais décodé
		`backup a\xe2\x80\xaeb`:                                            `backup a\xe2\x80\xaeb`, // sens d'écriture inversé
		`backup a\xff`:                                                     `backup a\xff`,
		`backup a\x2`:                                                      `backup a\x2`,
	} {
		if x := Tache(nom); x != attendu {
			t.Errorf("%s : %q", nom, x)
		}
	}
}
