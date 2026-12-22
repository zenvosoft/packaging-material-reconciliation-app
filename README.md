# Packaging Material Reconciliation App

Compares the packaging material issued to an order with what went into packs, what was wasted and what
came back to the store. Made for packing halls in pharma, food, cosmetics and other consumer goods.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data. It has not been used in production: try it with your
own orders and scales first.

## Features

- **Reconciliation by material:** issued, in packs, wasted, returned, difference and percentage against
  limits that you set for each material. Limits, costs and pack structure are copied to an order when it
  is planned, so later changes do not alter old results.
- **Closing rules:** an order closes only when each material is within its limits or has an approved
  explanation. The writer of an explanation cannot approve it, and an approval lapses when the figures change.
- **Line clearance** before the start and after the end, signed by one person and checked by another.
  Packing cannot start without it.
- **Lots:** new lots wait in quarantine. Only released lots that have not expired can be issued. Every lot
  has a stock ledger and a list of the batches that used it, for complaints and recalls.
- **Coded material** (batch number already printed on it) is refused as a return and has to be booked as waste.
- **Counting by weight:** gross and tare weight are turned into pieces or metres.
- **Mistakes** are taken back with a reason and stay visible. Closed orders can be reopened by a supervisor.
- **Loss report** in money by material, line, product or waste reason, with CSV export.
- **JSON API** for goods receipt, warehouse systems, reject counters and scales.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later. There are no other dependencies.

    go run .

Open http://127.0.0.1:8114. On the first start, the console prints a setup code for creating the
administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8114` | Address to listen on. Use `0.0.0.0:8114` to reach it from other computers |
| `DATA_DIR` | `data` | Folder for the database. Back it up, or use "Download backup" |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

## Set up

1. Add packaging lines and waste reasons under "Lines and reasons".
2. Add materials with unit, limits, planned waste, cost and, for counting by weight, the weight of one unit.
3. Add products and their pack structure, for example 1 carton for every pack and 1 shipper for every 24 packs.
4. Receive lots and release them.
5. Plan an order. Create at least two users who work on the line and one other person who approves.

A run then goes: issue material, clear the line, check the clearance, start, book waste, end with the pack
counts, return the rest, clear the line again, explain differences, close.

## Rules and formulas

- In packs = (good + sample + destroyed packs) × quantity for a pack. Pieces are rounded up.
- Accounted for = in packs + wasted + returned.
- Difference = issued − accounted for. A positive figure is missing material.
- Reconciled = accounted for ÷ issued × 100, rounded to two decimals before it is compared with the limits.
- Consumed = issued − returned. Standard = use in good packs × (1 + planned waste).
- Counted by weight = (gross − tare) × 1000 ÷ grams per unit. Pieces are rounded to the nearest whole piece.
- Unexplained in the loss report adds up the differences without their sign.
- The report period is the time at which packing ended. Costs are those copied to the order.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Packaging orders | `/orders` | Viewer |
| Lots | `/lots` | Viewer |
| Materials | `/materials` | Viewer |
| Products | `/products` | Viewer |
| Reconciliation results | `/reports/results` | Viewer |
| Loss report | `/reports/losses` | Viewer |
| Lines and reasons | `/lists` | Viewer |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
| --- | --- |
| Viewer | Read everything |
| Line operator | Also receive lots, issue, book waste and returns, sign and check clearances, count packs, write explanations |
| Packaging supervisor | Also plan, close, reopen and cancel orders, release and count lots, take entries back, approve explanations, manage materials, products and lists |
| Administrator | Also manage users, API tokens, the audit trail and backups |

## API

An administrator creates tokens under "API tokens".

    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8114/api/v1/orders?status=ended"
    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8114/api/v1/orders/PO-1001

    curl -X POST http://127.0.0.1:8114/api/v1/orders/PO-1001/entries -H "Authorization: Bearer TOKEN" \
      -d '{"kind":"waste","material":"CAR-10","lot":"C-100","qty":12,"reason":"JAM","coded":true,"ref":"rej-000187"}'

    curl -X POST http://127.0.0.1:8114/api/v1/orders/PO-1001/entries -H "Authorization: Bearer TOKEN" \
      -d '{"kind":"return","material":"FOIL-5","lot":"F-7","gross_kg":1.35,"tare_kg":0.5,"ref":"scale-0042"}'

    curl -X POST http://127.0.0.1:8114/api/v1/lots -H "Authorization: Bearer TOKEN" \
      -d '{"material":"FOIL-5","lot":"F-8","qty":2000,"supplier":"Folia","expiry":"2027-11-30","delivery_note":"DN-9"}'

`kind` is `issue`, `waste` or `return`. Send a unique `ref` with each entry: the same `ref` sent again
answers 200 and books nothing. A lot delivery has no such reference. Sending it twice adds it twice, so
check the lot before you repeat a request that failed. A refused request answers 422 with an `error` text.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/orders` | Viewer |
| GET | `/api/v1/orders/{number}` | Viewer |
| POST | `/api/v1/orders/{number}/entries` | Line operator |
| GET | `/api/v1/lots` | Viewer |
| POST | `/api/v1/lots` | Line operator |
<!-- /endpoints -->

## Limits

- It is not validated software and does not make a process compliant. For medicines, check your procedure
  against the rules that apply to you, for example the packaging chapter of the EU GMP Guide (EudraLex
  Volume 4, Part I, Chapter 5) or 21 CFR 211 Subpart G. The signatures are records of signed-in users, not electronic
  signatures under 21 CFR Part 11 or EU GMP Annex 11.
- The reconciliation limits, planned waste and clearance points come from you. The four clearance points of each
  stage are fixed in the page.
- Scales, reject counters and code readers connect through the JSON API only. There is no driver, and no
  real device was tested.
- One store and one currency, which is not named. Reels are not tracked one by one, only lots.
- One server process per data folder. The database is held in memory, so it suits one plant.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
