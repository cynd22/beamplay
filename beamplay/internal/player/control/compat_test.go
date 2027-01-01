package control

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"testing"
)

// Recorded on master 525f171 before moving any protocol implementation.
// The event cases use the shared UI samples' typed builders, not a generic
// map round-trip; requests cover every command and bad JSON/type errors.
// There is deliberately no recording mode in this test.
func TestProtocolCompatibility(t *testing.T) {
	type record struct{ Kind, Name, Input, Output, Error string }
	file, err := os.Open("testdata/protocol-before-extraction.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scan := bufio.NewScanner(file)
	cases := 0
	messages := protocolMessages()
	for scan.Scan() {
		var want record
		if err := json.Unmarshal(scan.Bytes(), &want); err != nil {
			t.Fatal(err)
		}
		t.Run(want.Kind+"/"+want.Name, func(t *testing.T) {
			var output []byte
			errorText := ""
			switch want.Kind {
			case "event":
				msg, ok := messages[want.Name]
				if !ok {
					t.Fatalf("missing typed sample %s", want.Name)
				}
				output = Line(msg)
			case "fallback":
				if want.Name == "float64" {
					output = Line(math.NaN())
				} else {
					output = Line(json.RawMessage(`{`))
				}
			case "request":
				req, err := DecodeRequest([]byte(want.Input))
				if err != nil {
					errorText = err.Error()
				} else {
					output = Line(req)
				}
			default:
				t.Fatalf("unknown case kind %s", want.Kind)
			}
			if string(output) != want.Output || errorText != want.Error {
				t.Fatalf("input %q\noutput %q\nwant   %q\nerror %q\nwant  %q", want.Input, output, want.Output, errorText, want.Error)
			}
		})
		cases++
	}
	if scan.Err() != nil {
		t.Fatal(scan.Err())
	}
	if cases != 72 {
		t.Fatalf("baseline has %d cases, want 72", cases)
	}
	t.Logf("%d master protocol cases: identical bytes and errors", cases)
}
