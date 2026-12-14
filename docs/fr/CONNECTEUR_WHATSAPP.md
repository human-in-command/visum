> 🇬🇧 [English version](../WHATSAPP_CONNECTOR.md)

# Connecteur WhatsApp (`whatsapp`)

> **Socle uniquement (bouchon).** La normalisation E.164 (`assistant/noyau/telephone.py`), le rattachement par numéro, le routage multi-comptes et le client REST partagé (`assistant/connecteurs/rest.py`) sont en place ; le transport complet arrive dans le lot suivant.

Connecte Visum à une passerelle REST **WhatsApp** auto-hébergée en HTTP/HTTPS, en pure bibliothèque standard Python (`assistant/connecteurs/whatsapp/`).

Mêmes garde-fous `preflight` (SHA-256), même parole du titulaire (`--approval`), mêmes mandats et styles. Texte brut uniquement (`TEXTE_BRUT = True`, `TEXTE_MAX = 4096`), images refusées, pas de création de groupe, et **l'envoi direct reste fermé tant que le titulaire ne pose pas `ENVOI=direct`**.

## Configuration

`~/.config/assistant/assistant.ini` :

```ini
[general]
default_country_code = 33

[espace.perso]
nom = Personnel
categorie = perso
actif = 1

[compte.wa-perso]
espace = perso
provider = whatsapp
envoi_mode = brouillon
```

Enregistrer les identifiants dans le coffre SQLite (jamais dans `assistant.ini`) :

```bash
visum connection --settings --connector whatsapp
```

Clés admises : `WHATSAPP_URL`, `WHATSAPP_USER`, `WHATSAPP_PASSWORD`, `WHATSAPP_DEVICE`, `WHATSAPP_PHONE`, `ENVOI`. `http://` n'est autorisé que vers loopback (`127.0.0.1`, `localhost`, `::1`), les réseaux privés RFC 1918, `100.64.0.0/10` et `*.ts.net` ; tout hôte public exige `https://`.

## Numéros & routage

Rattacher un numéro E.164 à une fiche existante (WhatsApp utilise un identifiant `wa:` unique, sinon `<chiffres>@s.whatsapp.net` depuis un numéro unique) :

```bash
visum person identity-add <person> --phone +33639980102
```

Pour un premier message 1-à-1, cibler explicitement le compte WhatsApp avec `--account` :

```bash
visum preflight open --action message --recipient <person> --account wa-perso --topic general --commitment no
visum propose --person <person> --account wa-perso --text "Bonjour" --judgment no --reason "accord titulaire"
visum send --proposal ID --preflight PF-N
```
