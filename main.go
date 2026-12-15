// Command lab-sample-barcode-chain-custody links a patient to the tubes drawn
// from them, prints a barcode label for each tube, and records a scan at every
// station the tube passes through — receipt, centrifuge, analyser, reporting —
// so that where a sample has been is a replayable record rather than somebody's
// recollection.
//
// It exists to stop one failure: a swapped sample producing a confidently
// wrong result for the wrong patient. Everything in it follows from that. The
// accession number carries a check character, so a misread label is refused
// rather than matched to the nearest tube. The custody log is append-only,
// hash-chained and never back-dated. Every state is replayed from the scans.
// And when the tool cannot be certain which patient a tube belongs to, it
// refuses and says why — it never guesses, and it never returns an empty
// answer with a success.
//
// It is one binary with no dependencies outside the Go standard library,
// including the Code 128 encoder. It serves a small web interface on the
// loopback address and stores everything in one plain JSON file on the same
// machine. It makes no outbound network connection of any kind: no telemetry,
// no update check, no cloud, no link to any laboratory information system.
//
// It does not generate reports. Report generation and report authenticity
// belong to a companion tool; this one stops when custody passes to whoever
// issues the report.
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/lab-sample-barcode-chain-custody/internal/custody"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on; loopback only unless you deliberately change it")
	data := flag.String("data", "./lab-sample-barcode-chain-custody-data.json", "path to the local data file")
	flag.Parse()

	if err := run(*addr, *data); err != nil {
		log.Fatalf("lab-sample-barcode-chain-custody: %v", err)
	}
}

func run(addr, data string) error {
	store, err := OpenStore(data)
	if err != nil {
		return err
	}

	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return fmt.Errorf("could not open the embedded interface: %w", err)
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}

	server := &http.Server{
		Handler:           NewServer(store, ui),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	var chain string
	store.Read(func(r *custody.Register) { chain = describeChain(r) })

	out := log.New(os.Stdout, "", 0)
	out.Printf("Lab sample barcode chain-of-custody")
	out.Printf("  open      http://%s", listener.Addr().String())
	out.Printf("  data file %s", store.Path())
	out.Printf("  custody   %s", chain)
	out.Printf("  offline   nothing is sent anywhere; stop with Ctrl-C")
	out.Printf("  warning   anyone who can log in to this machine can open that address while this is running")

	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// describeChain is the one line about the custody log printed at startup, so
// an edited data file is noticed when the tool is opened rather than when
// somebody needs the log.
func describeChain(r *custody.Register) string {
	status := r.Chain()
	switch {
	case status.Entries == 0:
		return "no scans recorded yet"
	case !status.Intact:
		return "BROKEN — " + status.Problem
	default:
		return fmt.Sprintf("%d scans, chain intact, head %s", status.Entries, status.Head[:12])
	}
}
