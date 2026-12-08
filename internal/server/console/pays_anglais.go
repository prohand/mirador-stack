// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"sync"

	"mirador-stack/internal/i18n"
)

// Noms des pays en anglais (SPEC § 159), pour les pays de la carte et les
// petits pays de la GéoIP (nomsPetitsPays). Noms usuels tirés de la table
// iso3166.tab de la base des fuseaux horaires (domaine public), un peu
// raccourcis (« Bosnia and Herzegovina », « DR Congo »).

// nomPaysL : nom d'un pays dans une langue (français : la carte ; anglais :
// cette table) ; vide s'il n'est pas connu.
func nomPaysL(l i18n.Langue, code string) string {
	if l == i18n.EN {
		if n, ok := nomsPaysEN[code]; ok {
			return n
		}
	}
	if n, ok := nomsPays[code]; ok {
		return n
	}
	return nomsPetitsPays[code]
}

var nomsPaysEN = map[string]string{
	"AD": "Andorra", "AE": "United Arab Emirates", "AF": "Afghanistan", "AG": "Antigua and Barbuda", "AL": "Albania",
	"AM": "Armenia", "AO": "Angola", "AR": "Argentina", "AT": "Austria", "AU": "Australia",
	"AW": "Aruba", "AX": "Åland Islands", "AZ": "Azerbaijan", "BA": "Bosnia and Herzegovina", "BB": "Barbados",
	"BD": "Bangladesh", "BE": "Belgium", "BF": "Burkina Faso", "BG": "Bulgaria", "BH": "Bahrain",
	"BI": "Burundi", "BJ": "Benin", "BM": "Bermuda", "BN": "Brunei", "BO": "Bolivia",
	"BR": "Brazil", "BS": "Bahamas", "BT": "Bhutan", "BW": "Botswana", "BY": "Belarus",
	"BZ": "Belize", "CA": "Canada", "CD": "DR Congo", "CF": "Central African Rep.", "CG": "Congo",
	"CH": "Switzerland", "CI": "Côte d'Ivoire", "CL": "Chile", "CM": "Cameroon", "CN": "China",
	"CO": "Colombia", "CR": "Costa Rica", "CU": "Cuba", "CV": "Cape Verde", "CW": "Curaçao",
	"CY": "Cyprus", "CZ": "Czechia", "DE": "Germany", "DJ": "Djibouti", "DK": "Denmark",
	"DM": "Dominica", "DO": "Dominican Republic", "DZ": "Algeria", "EC": "Ecuador", "EE": "Estonia",
	"EG": "Egypt", "EH": "Western Sahara", "ER": "Eritrea", "ES": "Spain", "ET": "Ethiopia",
	"FI": "Finland", "FJ": "Fiji", "FK": "Falkland Islands", "FM": "Micronesia", "FO": "Faroe Islands",
	"FR": "France", "GA": "Gabon", "GB": "United Kingdom", "GD": "Grenada", "GE": "Georgia",
	"GG": "Guernsey", "GH": "Ghana", "GI": "Gibraltar", "GL": "Greenland", "GM": "Gambia",
	"GN": "Guinea", "GP": "Guadeloupe", "GQ": "Equatorial Guinea", "GR": "Greece", "GT": "Guatemala",
	"GU": "Guam", "GW": "Guinea-Bissau", "GY": "Guyana", "HK": "Hong Kong", "HN": "Honduras",
	"HR": "Croatia", "HT": "Haiti", "HU": "Hungary", "ID": "Indonesia", "IE": "Ireland",
	"IL": "Israel", "IM": "Isle of Man", "IN": "India", "IQ": "Iraq", "IR": "Iran",
	"IS": "Iceland", "IT": "Italy", "JE": "Jersey", "JM": "Jamaica", "JO": "Jordan",
	"JP": "Japan", "KE": "Kenya", "KG": "Kyrgyzstan", "KH": "Cambodia", "KI": "Kiribati",
	"KM": "Comoros", "KN": "Saint Kitts and Nevis", "KP": "North Korea", "KR": "South Korea", "KW": "Kuwait",
	"KY": "Cayman Islands", "KZ": "Kazakhstan", "LA": "Laos", "LB": "Lebanon", "LC": "Saint Lucia",
	"LI": "Liechtenstein", "LK": "Sri Lanka", "LR": "Liberia", "LS": "Lesotho", "LT": "Lithuania",
	"LU": "Luxembourg", "LV": "Latvia", "LY": "Libya", "MA": "Morocco", "MC": "Monaco",
	"MD": "Moldova", "ME": "Montenegro", "MG": "Madagascar", "MH": "Marshall Islands", "MK": "North Macedonia",
	"ML": "Mali", "MM": "Myanmar", "MN": "Mongolia", "MO": "Macau", "MQ": "Martinique",
	"MR": "Mauritania", "MT": "Malta", "MU": "Mauritius", "MV": "Maldives", "MW": "Malawi",
	"MX": "Mexico", "MY": "Malaysia", "MZ": "Mozambique", "NA": "Namibia", "NC": "New Caledonia",
	"NE": "Niger", "NG": "Nigeria", "NI": "Nicaragua", "NL": "Netherlands", "NO": "Norway",
	"NP": "Nepal", "NR": "Nauru", "NZ": "New Zealand", "OM": "Oman", "PA": "Panama",
	"PE": "Peru", "PF": "French Polynesia", "PG": "Papua New Guinea", "PH": "Philippines", "PK": "Pakistan",
	"PL": "Poland", "PR": "Puerto Rico", "PS": "Palestine", "PT": "Portugal", "PW": "Palau",
	"PY": "Paraguay", "QA": "Qatar", "RE": "Réunion", "RO": "Romania", "RS": "Serbia",
	"RU": "Russia", "RW": "Rwanda", "SA": "Saudi Arabia", "SB": "Solomon Islands", "SC": "Seychelles",
	"SD": "Sudan", "SE": "Sweden", "SG": "Singapore", "SI": "Slovenia", "SK": "Slovakia",
	"SL": "Sierra Leone", "SM": "San Marino", "SN": "Senegal", "SO": "Somalia", "SR": "Suriname",
	"SS": "South Sudan", "ST": "Sao Tome and Principe", "SV": "El Salvador", "SX": "Sint Maarten", "SY": "Syria",
	"SZ": "Eswatini", "TD": "Chad", "TF": "French S. Terr.", "TG": "Togo", "TH": "Thailand",
	"TJ": "Tajikistan", "TL": "East Timor", "TM": "Turkmenistan", "TN": "Tunisia", "TO": "Tonga",
	"TR": "Turkey", "TT": "Trinidad and Tobago", "TV": "Tuvalu", "TW": "Taiwan", "TZ": "Tanzania",
	"UA": "Ukraine", "UG": "Uganda", "US": "United States", "UY": "Uruguay", "UZ": "Uzbekistan",
	"VA": "Vatican City", "VC": "Saint Vincent", "VE": "Venezuela", "VG": "British Virgin Islands", "VN": "Vietnam",
	"VU": "Vanuatu", "WS": "Samoa", "XK": "Kosovo", "YE": "Yemen", "YT": "Mayotte",
	"ZA": "South Africa", "ZM": "Zambia", "ZW": "Zimbabwe",
}

// paysFrVersEN : nom français d'un pays (complet ou court, comme
// nomCourtPays l'écrit) → nom anglais ; pour traduire les noms déjà mis
// dans une page (libFlux). Fait une fois, au premier besoin.
var paysFrVersEN = sync.OnceValue(func() map[string]string {
	m := map[string]string{}
	for code, en := range nomsPaysEN {
		if fr := nomPaysOuCode(code); fr != code {
			m[fr] = en
		}
		if court := nomCourtPays(code); court != code {
			n := []rune(en)
			if len(n) > 18 {
				n = append(n[:17], '…')
			}
			m[court] = string(n)
		}
	}
	return m
})

// paysEnAnglais : « Allemagne » → « Germany », aussi précédé d'un drapeau
// (« 🇩🇪 Allemagne ») ; faux si le texte n'est pas un nom de pays connu.
func paysEnAnglais(s string) (string, bool) {
	if en, ok := paysFrVersEN()[s]; ok {
		return en, true
	}
	if d, nom, ok := strings.Cut(s, " "); ok && d != "" && d[0] >= 0x80 {
		if en, ok := paysFrVersEN()[nom]; ok {
			return d + " " + en, true
		}
	}
	return "", false
}
