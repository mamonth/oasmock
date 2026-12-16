package loader

import (
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const timingExampleSpec = `
openapi: 3.0.3
info:
  title: Timing API
  version: 1.0.0
paths:
  /timed:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                timed:
                  x-mock-delay: "1500ms"
                  x-mock-drop: reset
                  value:
                    ok: true
`

/*
Scenario: OpenAPI example timing and drop extensions validate at load
Given an OpenAPI example with a valid duration delay and drop value
When the example extensions are validated
Then the example is accepted

Related spec scenarios: RS.EXT.55, RS.EXT.59
*/
func TestValidateOpenAPIExampleExtensions_Valid(t *testing.T) {
	t.Parallel()

	ldr := openapi3.NewLoader()
	spec, err := ldr.LoadFromData([]byte(timingExampleSpec))
	require.NoError(t, err)
	require.NoError(t, spec.Validate(ldr.Context))
	require.NoError(t, ValidateOpenAPIExampleExtensions(spec))
}

/*
Scenario: Invalid OpenAPI example delay or drop fails load validation
Given OpenAPI examples with an unparseable delay or unknown drop value
When the example extensions are validated
Then a clear validation error is returned

Related spec scenarios: RS.EXT.57, RS.EXT.60
*/
func TestValidateOpenAPIExampleExtensions_Invalid(t *testing.T) {
	t.Parallel()

	badDelay := `openapi: 3.0.3
info:
  title: Bad API
  version: 1.0.0
paths:
  /bad:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                bad:
                  x-mock-delay: soon
                  value: {ok: true}
`
	ldr := openapi3.NewLoader()
	spec, err := ldr.LoadFromData([]byte(badDelay))
	require.NoError(t, err)
	require.NoError(t, spec.Validate(ldr.Context))
	err = ValidateOpenAPIExampleExtensions(spec)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "delay")

	badDrop := `openapi: 3.0.3
info:
  title: Bad API
  version: 1.0.0
paths:
  /bad:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                bad:
                  x-mock-drop: hang
                  value: {ok: true}
`
	spec, err = ldr.LoadFromData([]byte(badDrop))
	require.NoError(t, err)
	require.NoError(t, spec.Validate(ldr.Context))
	err = ValidateOpenAPIExampleExtensions(spec)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "x-mock-drop")
}
