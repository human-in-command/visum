"""Tests purs de la configuration multi-espaces / multi-comptes : `[espace.*]` + `[compte.*]` (dont la pause
d'un espace `actif = 0`) et rétrocompatibilité `[connecteurs]`/`[connecteur]`."""
import configparser
import unittest

from assistant.noyau import espaces as esp_pur


class TestConfigEspaces(unittest.TestCase):
    def test_config_multi_espaces_pause_et_retrocompat(self):
        c = configparser.ConfigParser()
        c.read_string("""
[espace.pro]
nom = Entreprise A
categorie = pro
actif = 1

[espace.perso]
nom = Personnel
categorie = perso
actif = 1

[espace.client-b]
nom = Client B
categorie = pro
actif = 0

[compte.m365-pro]
espace = pro
provider = m365
identifiant = camille@entreprise-a.test
envoi_mode = direct

[compte.google-perso]
espace = perso
provider = gmail
identifiant = camille@gmail.com
envoi_mode = brouillon

[compte.gmail-client-b]
espace = client-b
provider = gmail
identifiant = camille@client-b.test
""")
        esps, cpts = esp_pur.lire_config(c)
        esp_map = {e["slug"]: e for e in esps}
        actifs = esp_pur.filtrer_comptes(cpts, esp_map, seulement_actifs=True)
        # L'espace client-b en pause (actif=0) est automatiquement exclu
        self.assertEqual([x["slug"] for x in actifs], ["m365-pro", "google-perso"])
        self.assertEqual([x["slug"] for x in esp_pur.filtrer_comptes(cpts, esp_map, categorie="perso")], ["google-perso"])
        self.assertEqual([x["slug"] for x in esp_pur.filtrer_comptes(cpts, esp_map, outil="gcal")], ["google-perso"])

        # Rétrocompatibilité [connecteurs] actifs = m365, gmail
        c2 = configparser.ConfigParser()
        c2.read_string("[connecteurs]\nactifs = m365, gmail\n")
        _, cpts2 = esp_pur.lire_config(c2)
        self.assertEqual([x["provider"] for x in cpts2], ["m365", "gmail"])


if __name__ == "__main__":
    unittest.main()
