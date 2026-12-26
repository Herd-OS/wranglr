package main

import (
	"bytes"
	"encoding/json"
	"errors"
)

// Validate only the private selection objects on the original bytes, before
// missing or null indices can be normalized to zero by ordinary Go decoding.
// Keep the shared post-draft decoder and historical wire format unchanged.
type privateSelection continuationSelection

func (s *privateSelection) UnmarshalJSON(raw []byte) error {
	if err := decodeExactTriage(raw, (*continuationSelection)(s)); err != nil {
		return errors.New("private finding needs an explicit integer index and complete location")
	}
	return nil
}

type privateFindingFields struct {
	Findings   []privateSelection `json:"findings"`
	Selections []privateSelection `json:"next_selections"`
	Groups     []struct {
		Entries []privateSelection `json:"entries"`
		Triage  struct {
			Reopen struct {
				Entry privateSelection `json:"entry"`
			} `json:"reopen"`
		} `json:"triage"`
	} `json:"groups"`
}

func checkPrivateRecord(raw []byte) error {
	if err := validateJSONKeys(json.NewDecoder(bytes.NewReader(raw)), false, foldJSONFieldName); err != nil {
		return err
	}
	var fields struct {
		Decision privateFindingFields `json:"lead_decision"`
		Local    struct {
			privateFindingFields
			Inspection privateFindingFields `json:"inspection"`
		} `json:"local"`
	}
	return json.Unmarshal(raw, &fields)
}
