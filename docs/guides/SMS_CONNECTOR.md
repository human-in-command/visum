> 🇫🇷 [Version française](../fr/CONNECTEUR_SMS.md)

# SMS Gateway Connector (`sms_gateway`)

> **Credit:** this connector talks to the open-source [android-sms-gateway](https://github.com/capcom6/android-sms-gateway) project by capcom6 (Apache-2.0). Thank you to that project and its contributors: the Android app, its local server, and its API make this connector possible.

Connects Visum to a self-hosted **Android SMS Gateway** over HTTP/HTTPS, using only the Go standard library (`internal/connectors/smsgateway/`). Reading uses the gateway inbox; sending posts one message and then reads back its state. The shared HTTP rules live in `internal/connectors/client.go`, and phone number handling in `internal/core/memory_phone.go`.

This connector is **100% optional**. It composes freely next to Microsoft 365, Gmail, and IMAP accounts in the same install: nothing forces its use, and disabling it never affects the other accounts.

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles as every other connector. Plain text only (`TEXTE_BRUT = True`, `TEXTE_MAX = 1600`), no inline images, no group creation, and **direct sending stays closed until the owner sets `ENVOI=direct`** in the vault (see below).

## Step-by-step setup (humans and AI agents, any workstation)

### 1. Install the app on the Android phone and enable its local server

1. Install **SMS Gateway** from the upstream project linked at the top of this page, and grant it the SMS permissions it asks for (read and send SMS, phone state, notifications).
2. Open the app settings and enable **Local Server** mode.
3. In that mode, create the local user and password the app asks for, and note the address and port the app shows for its local server. Keep this password secret: it goes only into the Visum vault (step 3), never into a config file, a log, or a message.

### 2. Reach the phone only over a private network

The phone and the machine running Visum must reach each other on a private network only: your home LAN, or a private overlay such as Tailscale.

- On a LAN, use the phone's private address shown by the app.
- With Tailscale, use the phone's tailnet name (a `*.ts.net` name) or its tailnet address while both devices are on the same tailnet.

Plain `http://` is accepted by Visum only for loopback, RFC 1918 private networks, `100.64.0.0/10`, and `*.ts.net` names. Any public host requires `https://`, and credentials in the URL itself are always refused.

### 3. Store the connector settings in the vault

In `~/.config/assistant/assistant.ini` you declare the account (step 4); the secrets themselves live only in the SQLite vault, never in that file:

```bash
visum connection --settings --connector sms_gateway
```

Accepted keys: `SMS_GATEWAY_URL` (the local server address from step 1), `SMS_GATEWAY_USER`, `SMS_GATEWAY_PASSWORD`, `SMS_GATEWAY_PHONE` (the phone's own number, in E.164 form such as `+33...`, used to recognise the owner), and `ENVOI`. Leave `ENVOI` unset or set to a value other than `direct` while testing: then every send is refused with an explanation. Only the owner turns direct sending on, by setting `ENVOI=direct` here.

### 4. Declare the account

```ini
[general]
default_country_code = 33

[espace.perso]
nom = Personal
categorie = perso
actif = 1

[compte.sms-perso]
espace = perso
provider = sms_gateway
envoi_mode = brouillon
```

### 5. Attach phone numbers to people

Attach an E.164 phone number to an existing person, so incoming SMS from that number is filed on the right person:

```bash
visum person identity-add <person> --phone +33639980102
```

Senders whose identifier cannot be read as a phone number (short codes, alphanumeric senders) are kept as messages with no phone identity: no person is created or matched from the name alone.

### First collection

The chats are read by `visum collect --teams`: the option keeps its historical name and covers every chat connector. `visum collect` alone reads mail and calendars, which this connector does not have, and says that nothing was read. Agree with the owner how far back to look in the history, then run:

```bash
visum collect --teams --account sms-perso
```

The scheduled chat pass of the [install guide](INSTALL.md) runs the same command every minute.

## Using it

When starting a 1-on-1 message, target the SMS account explicitly with `--account`:

```bash
visum preflight open --action message --recipient <person> --account sms-perso --topic general --commitment no
visum propose --person <person> --account sms-perso --text "Hello" --judgment no --reason "owner check"
visum send --proposal ID --preflight PF-N
```

## Known limits

- **Turn off RCS chats on Android** (the "Chats" feature in the phone messaging app): with RCS on, the phone moves conversation traffic out of classic SMS, and the gateway inbox no longer sees those messages. Classic SMS only.
- **V1: SMS typed by hand on the phone do not come back.** Messages you write directly in the phone app are not reported by the gateway inbox endpoint this connector reads, so Visum only sees SMS received on the phone plus what Visum itself sends through the gateway.
- **Each collection pass reads the gateway health first** (`GET /health`): a refused or failed read fails the pass with its code (`auth_required`, `rate_limited`…), counted by the health of the collection; a gateway that answers `fail` gives a warning naming the failing checks (for example `battery:level`) and its inbox is still read. A gateway without a health route is read as before.
- **Page limit:** a pass reads at most 10 pages of 100 inbox messages, from 72 hours before its cursor (see below). The gateway answers **newest first**, so when the tenth page is full the older messages are never read: the pass warns and records a `page_limit` gap on the `inbox` channel, from the cursor to the oldest message read (an unknown start is completed with the time of the last read when that is not after the oldest message read, and stays unknown otherwise). Were a gateway to answer oldest first, nothing would be skipped: the pass only warns, and the next one reads on. The first pass records no gap. The connector has no history reader, so such a gap is reported, not filled automatically.
- **An SMS that cannot be read is not dropped in silence:** one whose `id` or `createdAt` is missing or unreadable is named in a warning of the pass (`sms:<id>`, or `sms:?` and a short digest of its content when it has no id) and recorded as an `unreadable_message` gap, which `collection state` lists with its fill state `no_reader`. The margin reads the same SMS again at each pass, so the gap is recorded once while it stays open. Its text is never shown.
- **Late SMS:** an SMS delivered late (phone off or out of reach, slow clock) is stamped before the newest one already collected, so each pass asks again for the 72 hours before its cursor; what is already stored is not added twice and wakes nothing. **Lost for good:** an SMS more than 72 hours late, and one stamped before the first pass or before the update that added this margin (the margin never goes back further). With more than 1,000 SMS in the margin, the oldest ones are not asked again.
- Plain text only, 1600 characters at most, one recipient per chat, no group creation, no reactions, and no mail: those operations are refused with a clear explanation.
