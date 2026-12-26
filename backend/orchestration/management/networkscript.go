package management

import (
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
	"heracles/backend/schema/render"
)

// NetworkScript returns the script a deploy runs on a network node with this
// device, schema.RedactedSecret in place of each secret field; CustomLines are
// as written. A device a save would
// refuse is ErrInvalidContent.
func (o *Library) NetworkScript(device schema.NetworkDeviceConfig) (string, error) {
	valid, err := scenario.ValidateNetworkDevice(device)
	if err != nil {
		return "", err
	}
	schema.ExtractSecrets(valid, nil)
	return render.NetworkScript(valid), nil
}
