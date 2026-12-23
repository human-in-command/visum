// The hand scan of a vocabulary answers what encoding/json answers, or gives way to it.

package core

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestScanUnigramVocabAnswersAsTheDecoder(t *testing.T) {
	scanned := []string{
		`[]`,
		`[["a",0.0],["b",-1.5e2]]`,
		"[ [ \"▁é\" , -3 ] ,\n\t[\"\",0] ]",
		`[["\"],[",-1],["\\",-2],["\u0041\ud83d\ude00",-3],["a]b,c",-4]]`,
		"[[\"\xff\",-1]]",
	}
	for _, raw := range scanned {
		got, ok := scanUnigramVocab(raw)
		want, err := decodeUnigramVocab(json.RawMessage(raw))
		if !ok || err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: scan %v (%v), decoder %v (%v)", raw, got, ok, want, err)
		}
	}
	for _, raw := range []string{`{}`, `[["a"]]`, `[["a",1,2]]`, `[[1,1]]`, `[["a","b"]]`, `[[null,1]]`, `[["a",null]]`} {
		if _, ok := scanUnigramVocab(raw); ok {
			t.Errorf("%q: the scan must give way to the decoder", raw)
		}
	}
}
