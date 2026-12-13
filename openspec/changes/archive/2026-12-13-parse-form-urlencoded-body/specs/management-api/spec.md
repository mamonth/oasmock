# Spec Delta

## ADDED Requirements

### Requirement: Parsed and raw request bodies in history
The request history item SHALL expose the parsed request body under `body` and the original body text under `rawBody`. For `application/x-www-form-urlencoded` requests `body` SHALL be a map of decoded fields; for JSON requests `body` SHALL remain the JSON value. `rawBody` SHALL be omitted when the request has no body.

#### Scenario RS.MAPI.40: Parsed form body and raw body in history
- **WHEN** a form-urlencoded request is processed
- **THEN** the history item `body` contains the parsed fields such as `newClientOrderId` and `quantity`
- **AND** `rawBody` contains the original encoded body text

#### Scenario RS.MAPI.41: JSON request history is unchanged
- **WHEN** a JSON request is processed
- **THEN** the history item `body` remains the JSON value
- **AND** `rawBody` contains the original JSON text

#### Scenario RS.MAPI.42: Body-less request history
- **WHEN** a request with no body is processed
- **THEN** the history item `body` is null
- **AND** `rawBody` is omitted
