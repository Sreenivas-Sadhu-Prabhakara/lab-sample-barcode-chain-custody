# Lab Sample Barcode Chain-of-Custody

A free, single-binary tool for a small diagnostic laboratory. Register the patient, print a barcode label for every tube, and scan at each station — receipt, centrifuge, analyser, reporting — so that **where a sample has been is a replayable record rather than somebody's recollection**.

It exists to stop one failure: **a swapped sample producing a confidently wrong result for the wrong patient.** Everything in it follows from that.

It runs on your own machine, serves a small web interface from the binary itself, and stores everything in one local JSON file. It makes no outbound network call of any kind. The Code 128 encoder is written out in this repository; there is no dependency outside the Go standard library.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/) — free tools for small businesses.

## What it does

**It makes a tube identify itself.** Each tube gets an accession number of the shape `SVL-26-000137-5`: your laboratory's code, the year, a serial, and a **check character** over all of it. The check character is the point. A Code 128 symbol has one of its own, but a scanner strips it — what reaches the tool is plain text, and a wedge scanner that drops a character, or a technician reading `000137` off a tube in poor light as `000138`, sends a string that is perfectly well formed and belongs to somebody else. With the check character, that string is refused. Two tubes in the same rack can never have numbers one character apart.

**It refuses rather than guesses.** When the tool cannot be certain which patient a tube belongs to, it says so and names the reason. There are five ways it can be uncertain and all five are loud: the scanned string is not an accession number; its check character does not agree with its body; it is a good number for a tube nobody registered; more than one tube answers to it; or the tube's patient record is missing. It never returns the nearest match, and there is no code path anywhere that answers an unanswerable question with an empty result and a success.

**It keeps an append-only custody log.** Timestamped, never edited, never back-dated, never deleted — there is no method in the code that changes an entry or removes one. Entries are chained by SHA-256, so an edit made outside the tool is detectable, and the tool refuses to load a data file whose chain is broken rather than carrying on telling people whose blood is in which tube.

**It replays, it does not remember.** There is no "current station" field anywhere. Where a tube has got to is computed from its scans every time it is asked for, so the log and the worklist cannot disagree.

**It catches the scans that cause mix-ups.** A scan for a tube nobody registered. A second scan at a station already done. The analyser before the centrifuge. Anything at all after the sample was rejected. The centrifuge for a whole-blood tube that is never spun. Each is refused with a sentence that says which station is missing or what already happened.

**It records refusals too.** A refused scan is written to the custody log. That is deliberate: somebody had a sample in their hand and it did not get where it was going, and three weeks later that entry is the only thing that explains why the sample was recollected.

### What it deliberately does not do

**It does not generate reports.** Report generation and report authenticity are a companion tool's job — [lab-report-generator-qr-verify](https://sreenivas-sadhu-prabhakara.github.io/lab-report-generator-qr-verify/). This one owns sample custody only, and stops when custody passes to whoever issues the report.

It is also not a LIS, not an analyser interface, not a billing system and not connected to anything.

## Who it's for

Small diagnostic laboratories and collection centres in **India** and the **Philippines** — the ones where the person who draws the blood is also the person who runs the analyser, and where sample identity is kept straight by handwriting on a tube and the memory of whoever is on shift. One or two benches, a desktop label printer, and a cheap keyboard-wedge barcode scanner is the whole hardware requirement.

## The named rules

| What it implements | Basis |
| --- | --- |
| A pre-analytical record: patient identity, patient-to-tube linkage, custody at each station, and sample rejection with a reason | The kind of record a medical laboratory is expected to keep under **NABL 112, Specific Criteria for Accreditation of Medical Laboratories** (India), applied alongside **ISO 15189** |
| Code 128, Code Set B, with the modulo-103 symbol check character | The Code 128 symbology (ISO/IEC 15417). The symbol table, the check rule and what has actually been verified are set out below |
| The accession number's own check character: modulo-37 polynomial over a base-36 alphabet, `*` as the supplementary symbol | The construction **ISO/IEC 7064** describes as MOD 37-2. See *Scope and accuracy* for what was and was not verified |
| Cap colours shown as a note only, never reasoned from | **ISO 6710** covers single-use containers for venous blood specimen collection; the colour on the cap in front of you is the manufacturer's and varies |

**This tool implements no clause of NABL 112, and no clause number from it appears anywhere in this repository.** We have not quoted a requirement from it, a retention period, or a list of mandatory fields, because we cannot attribute one. What this gives you is the record itself. Which clauses apply to you, what has to be in them and how long they must be kept are set by the **current issue** of NABL 112 and ISO 15189, and every parameter of that kind in this tool is editable and labelled *check current rules*.

There is exactly one such parameter: the **limit between collection and receipt**, in hours. It ships at nought — not set — and until you set it the tool says nothing about delay. There is no universal figure; it depends on the analyte, the tube and the transport, and the only limit that applies to you is the one your own laboratory has documented.

The **rejection reasons** — haemolysed, clotted, insufficient volume, wrong tube, unlabelled, mislabelled, leaked, delayed, expired tube — are this laboratory's own list, shipped with the reasons small laboratories write on their rejection registers. They come from no standard and none is claimed for them. Edit them to match your own documented criteria.

## Install and run

One binary, nothing outside the Go standard library. With Go 1.25 or later:

```sh
# build it once, then run the binary anywhere
go build -o lab-sample-barcode-chain-custody .
./lab-sample-barcode-chain-custody

# or run it straight from the source directory
go run .

# choose a different port or data file
./lab-sample-barcode-chain-custody -addr 127.0.0.1:8137 -data ~/custody.json
```

Then open <http://127.0.0.1:8080/>.

| Flag | Default | Meaning |
| --- | --- | --- |
| `-addr` | `127.0.0.1:8080` | Address to listen on. Loopback only, so the tool is not reachable from your network. |
| `-data` | `./lab-sample-barcode-chain-custody-data.json` | Path to the local data file. |

Run the tests with `go test ./...`.

Start under **Settings**: set your laboratory's name and its code — one to five letters, which begins every accession number you issue. Check the tube types and their routes against how your own bench actually works. Then register a patient and print the labels.

### Printing labels

Each label comes out as an SVG sized in millimetres: about **49.8mm × 25mm**, which lands on ordinary 50mm label stock. The barcode is Code 128 at a quarter of a millimetre a module, with the ten-module quiet zones the symbology requires. Print at 100 per cent — "fit to page" will shrink the modules and the symbol will stop scanning.

**Print one and scan it with the reader you actually own before you rely on it.** See below.

## Where your data is stored, and exactly who can read it

In the single JSON file named by `-data`. It holds **patient names, ages, phone numbers, the tubes drawn from them and the whole custody log**. That is health data. The path is printed when the tool starts and shown in the interface.

It is written with file mode `0600` — owner read and write, nobody else — and written atomically, to a temporary file in the same directory then renamed into place, so an interrupted write cannot corrupt what you already had.

**Who can read it, precisely:**

- The operating-system user account that runs the tool. That is what `0600` means and all it means.
- Anyone who can log in to that machine as that account — so anyone who knows that account's password, or finds it unlocked.
- Anyone with `root` or Administrator access on that machine. File permissions do not stop them.
- Anyone holding a backup, disk image, or copy of the file — including an automatic cloud backup folder. **Do not put the data file in a synced folder** unless you have decided, deliberately, that the sync provider may hold patient records.
- Anyone who can read the disk itself: a stolen laptop with no full-disk encryption, a decommissioned drive, a recovered USB stick. The file is not encrypted. Turn on full-disk encryption on the machine that holds it.
- **While the tool is running, any user logged in to that machine.** The interface and the API are served on the loopback address with **no password**, so any process or logged-in user on the same computer can open `http://127.0.0.1:8080/` and read everything. This is the one that surprises people. On a shared front-desk computer, stop the tool when you walk away.

Nothing else can read it. The tool makes **no outbound network call of any kind** — no account, no telemetry, no analytics, no update check, no third-party script or font, and no connection to any laboratory information system, insurer or portal. The interface is embedded in the binary and talks only to the same loopback address.

The two CSV exports are deliberately different. **The custody log export carries no patient details at all** — an accession number, a station, a time, an operator and an outcome — so you can hand your custody trail to an assessor, a referring clinician or an insurer without handing over who the samples came from. **The tube register export is the one with names in it.** Only that one needs to stay inside.

## What has been verified about the barcode, and what has not

The Code 128 encoder is implemented here from the symbology's own rules, with nothing outside the standard library. **Verified in `internal/custody/code128_test.go`:**

- The 107-row symbol character table satisfies every structural rule of Code 128 that can be checked *without* the table — six elements and eleven modules for a data or start character, seven and thirteen for the stop character, every element one to four modules wide, an even number of bar modules in every character, and no two characters sharing a pattern. A single mistyped digit anywhere in the table fails this.
- Five patterns given in the symbology's own description — the three start characters, the stop character, and the pattern for value 0 — come out of the table byte for byte.
- The modulo-103 check character matches values computed outside this program, including one worked by hand in the test's comment.
- Two complete symbols, start to stop, match module strings computed outside this program.
- Everything the encoder produces is read back correctly by a decoder, and a symbol with one module flipped, a replaced check character, a missing stop or a non-Set-B start is refused rather than misread.
- A scan of a label's barcode and a scan of the number printed underneath it resolve to the same tube. If that were ever untrue, this tool would itself be causing the mix-up.

**NOT verified, and not claimed anywhere:** that a physical barcode scanner reads a label printed from this tool. We have no scanner to test against. Print one label and scan it with the reader you own before you rely on it — which you should do with any new label stock and any new printer in any case.

The accession number's own check character is the construction ISO/IEC 7064 calls MOD 37-2. **We did not check it against a published test vector from that standard.** What we did instead is demonstrate the property a laboratory actually needs, in `internal/custody/accession_test.go`: across a sample of some three thousand accession numbers, **every single-character substitution anywhere in the number — 1,296,864 of them — and every transposition of two adjacent characters is refused**; and across all 999,999 serials one year can hold, **no two neighbouring accession numbers differ in fewer than two characters**. Both hold in general because the modulus is prime and the weights are powers of two.

## Scope and accuracy

**There is no edit and no delete for a patient or a tube, anywhere.** If a name goes in wrongly, those tubes are rejected and the sample is recollected — which is what a laboratory has to do anyway, because you cannot peel a label off a tube and have the custody trail still mean anything. A tool that let you retype the name would turn the record into a story.

**Tamper evidence is not tamper proofing.** The hash chain means an edit to one awkward line is detected. Anybody who can write the data file can rewrite the whole chain and produce a consistent one; what stops that is writing down the head hash at the end of a day — the interface shows it — because any later change to any earlier entry gives a different head. Truncating the end of the log leaves a chain that still verifies, and the head hash is the only thing that catches it.

**It knows only what you typed in.** A tube that was never registered cannot appear, a name typed wrongly stays wrong, and a scan that nobody made is a gap in the trail, not an error the tool can raise.

**A route is a convention, yours.** The default routes — serum spun before the analyser, EDTA whole blood not spun — are how most small laboratories work, and they are a starting point you edit. Changing a route changes what happens next and never what already happened: every tube carries the route it was registered with.

**The barcode is Code 128 Set B only.** No Set A, no Set C, no shift or function characters. An all-digit payload would be half the width in Set C; this tool never generates one.

**It is not a medical device, not a diagnosis, and not accreditation.** It is a record-keeping tool. Having a good pre-analytical record is necessary for accreditation and nowhere near sufficient, and no part of this tool should be read as a statement about what NABL, ISO 15189 or any assessor requires of you. Confirm that with the current issue of the standards and with your own assessor.

MIT licensed.
