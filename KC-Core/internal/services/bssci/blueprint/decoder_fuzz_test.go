package blueprint

import (
	"encoding/json"
	"testing"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// FuzzDecode requires that no blueprint and no payload stops the decoder, and that every result can be stored as JSON.
func FuzzDecode(f *testing.F) {
	for _, format := range []string{
		`"payload":[{"name":"a","size":12,"type":"int","func":"$/$b+pow($,2)"},{"name":"b","size":4,"type":"uint"},{"name":"r","size":-1,"type":"string"}]`,
		`"littleEndian":true,"payload":[{"name":"f","size":32,"type":"float"},{"name":"o","size":8,"type":"enum","offset":8,"enum":{"1":"x"}}]`,
		`"payload":[{"name":"a","size":8,"type":"bool"},{"name":"b","size":16,"type":"float","condition":"$a && size>2"}],"virtual":[{"name":"v","func":"$b<<$a"}]`,
	} {
		f.Add(uplinkSpec(format), []byte{0x3f, 0x80, 0x00, 0x01})
	}
	decoder, err := NewDecoderService(logger.NewNop(), ApplicationLayer{Keys: &recordedKeys{}, Counters: &memoryCounters{}, Heard: heardNumbers{}})
	if err != nil {
		f.Fatalf("NewDecoderService: %v", err)
	}
	f.Fuzz(func(t *testing.T, spec string, payload []byte) {
		result, err := decoder.Decode(testutil.TestContext(), &models.Blueprint{SpecJSON: json.RawMessage(spec)}, payload, 0, nil, nil)
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if result.Success == (result.ErrorCode != "") {
			t.Fatalf("result = %+v", result)
		}
		if _, err := json.Marshal(result.DecodedData); err != nil {
			t.Fatalf("result cannot be stored: %v", err)
		}
	})
}
