package manscdp

import (
	"errors"
	"testing"
)

func TestCatalogParentalPresence(t *testing.T) {
	for _, declaration := range []string{"", "<Parental>0</Parental>", "<Parental>1</Parental>"} {
		body := []byte(`<Response><CmdType>Catalog</CmdType><DeviceList><Item><DeviceID>camera</DeviceID>` + declaration + `</Item></DeviceList></Response>`)
		response, err := ParseCatalogResponse(body)
		if err != nil {
			t.Fatal(err)
		}
		item := response.DeviceList.Items[0]
		if item.ParentalPresent != (declaration != "") {
			t.Fatalf("presence for %q: %+v", declaration, item)
		}
		if declaration == "<Parental>1</Parental>" && item.Parental != 1 {
			t.Fatalf("lost Parental value: %+v", item)
		}
	}
}

func TestCatalogResponseDistinguishesExplicitEmptyFromMissingTotal(t *testing.T) {
	for _, total := range []string{"", "<SumNum>0</SumNum>", "<SumNum>2</SumNum>"} {
		resp, err := ParseCatalogResponse([]byte(`<Response><CmdType>Catalog</CmdType><SN>1</SN><DeviceID>device</DeviceID>` + total + `<DeviceList Num="0"/></Response>`))
		if err != nil {
			t.Fatal(err)
		}
		if resp.SumNumPresent != (total != "") {
			t.Fatalf("SumNum presence for %q = %v", total, resp.SumNumPresent)
		}
	}
}

func TestCatalogResponseRequiresUnambiguousTotalWhenPresent(t *testing.T) {
	for _, total := range []string{
		`<SumNum/>`, `<SumNum></SumNum>`, `<SumNum> </SumNum>`,
		`<SumNum>7</SumNum><SumNum>0</SumNum>`, `<SumNum>0</SumNum><SumNum>0</SumNum>`,
		`<SumNum>not-a-number</SumNum>`, `<SumNum>99999999999999999999999</SumNum>`,
	} {
		body := []byte(`<Response><CmdType>Catalog</CmdType><SN>17</SN><DeviceID>device</DeviceID>` + total + `<DeviceList Num="0"/></Response>`)
		_, err := ParseCatalogResponse(body)
		var invalid *CatalogResponseError
		if !errors.As(err, &invalid) || invalid.SN != 17 || invalid.DeviceID != "device" {
			t.Errorf("expected identified failure for %s, got %v", total, err)
		}
	}
	for _, value := range []string{" 0012 ", "\n12\r\n", "<![CDATA[12]]>"} {
		resp, err := ParseCatalogResponse([]byte(`<Response><SumNum>` + value + `</SumNum></Response>`))
		if err != nil || !resp.SumNumPresent || resp.SumNum != 12 {
			t.Errorf("valid total %q: response=%+v err=%v", value, resp, err)
		}
	}
}
