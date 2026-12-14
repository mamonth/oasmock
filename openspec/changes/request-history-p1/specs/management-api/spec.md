# Spec Delta

## MODIFIED Requirements

### Requirement: Request history endpoint
The mock server SHALL provide `GET /_mock/requests` to retrieve request history, filtered, ordered by sequence, and paginated.

#### Scenario RS.MAPI.7: Retrieving all requests
- **WHEN** a GET request is sent to `/_mock/requests` without query parameters
- **THEN** the server responds with up to 1000 most recent requests, newest first

#### Scenario RS.MAPI.8: Filtering by path
- **WHEN** a `path` query parameter is provided
- **THEN** the server returns only requests matching that path exactly

#### Scenario RS.MAPI.9: Filtering by method
- **WHEN** a `method` query parameter is provided (an HTTP method or `async`)
- **THEN** the server returns only requests with that method

#### Scenario RS.MAPI.10: Pagination with limit and offset
- **WHEN** `limit` and `offset` query parameters are provided
- **THEN** the server returns at most `limit` requests starting from `offset` in the requested order

#### Scenario RS.MAPI.11: Filtering by time range
- **WHEN** `time_from` and/or `time_till` query parameters are provided (milliseconds since epoch, inclusive)
- **THEN** the server returns only requests within the specified time range

#### Scenario RS.MAPI.12: Limit exceeding maximum
- **WHEN** `limit` is greater than 1000
- **THEN** the server caps the limit to 1000

### Requirement: Request history data format
The request history SHALL include timestamp, URL, method, headers, parsed body, sequence, protocol, direction, resolved path (omitted when equal to the route path), and response code.

#### Scenario RS.MAPI.13: Request history item structure
- **WHEN** a request is processed by the mock server
- **THEN** an entry is added to history containing `ts`, `url`, `method`, `headers`, and `body` fields

#### Scenario RS.MAPI.51: Request history item metadata
- **WHEN** a request history item is returned by `/_mock/requests`
- **THEN** it also contains `seq`, `protocol`, `direction`, and `responseCode`, plus `resolvedPath` when it differs from the route path

## ADDED Requirements

### Requirement: Request history ordering and cursor
History results SHALL be ordered by the monotonic `seq`, and `from_seq` SHALL be an exclusive direction-aware cursor.

#### Scenario RS.MAPI.40: Default ordering returns newest first
- **WHEN** `order` is omitted
- **THEN** results are returned in descending `seq` order (newest first)

#### Scenario RS.MAPI.41: Explicit ascending order
- **WHEN** `order=asc`
- **THEN** results are returned in ascending `seq` order (oldest first)

#### Scenario RS.MAPI.48: Cursor paging with from_seq
- **WHEN** `from_seq` is provided
- **THEN** `order=asc` returns records with `seq > from_seq` and `order=desc` returns records with `seq < from_seq`, without losing or duplicating records that share a millisecond timestamp

### Requirement: Request history path filters
History SHALL support glob and prefix path filters matching the resolved request path.

#### Scenario RS.MAPI.42: Filtering by path glob
- **WHEN** a `path_glob` query parameter is provided
- **THEN** the server returns only records whose resolved path matches the glob, where `*` matches any characters including `/`

#### Scenario RS.MAPI.43: Filtering by path prefix
- **WHEN** a `path_prefix` query parameter is provided
- **THEN** the server returns only records whose resolved path starts with that prefix

### Requirement: Request history field filters
History SHALL support filtering on protocol, response code, body fields, and query fields.

#### Scenario RS.MAPI.44: Filtering by protocol
- **WHEN** a `protocol` query parameter is provided (`http`, `ws`, or `signalr`)
- **THEN** the server returns only records recorded for that protocol

#### Scenario RS.MAPI.45: Filtering by response code
- **WHEN** a `response_code` query parameter is provided
- **THEN** the server returns only records whose response status code equals that value

#### Scenario RS.MAPI.46: Filtering by JSON body field
- **WHEN** a `body.<field>` query parameter is provided and the record body is JSON
- **THEN** the server returns only records whose value at the dotted field path equals the parameter value

#### Scenario RS.MAPI.47: Filtering by form body field
- **WHEN** a `body.<field>` query parameter is provided and the record body is `application/x-www-form-urlencoded`
- **THEN** the server returns only records whose form field named by the literal remainder of the parameter equals the value

#### Scenario RS.MAPI.52: Filtering by query field
- **WHEN** a `query.<field>` query parameter is provided
- **THEN** the server returns only records whose raw query contains that field with the value

### Requirement: Request history query validation
Malformed request-history query parameters SHALL be rejected with HTTP 400.

#### Scenario RS.MAPI.49: Invalid query parameter
- **WHEN** a request-history parameter has an invalid value (for example non-numeric `time_from`, `from_seq`, `offset`, `limit`, or `response_code`, or an unknown `order` or `protocol`)
- **THEN** the server responds with HTTP 400 and returns no history page

### Requirement: Management traffic excluded from request history
The server SHALL NOT record requests to management endpoints under `/_mock/` in request history.

#### Scenario RS.MAPI.50: Management request not recorded
- **WHEN** a client calls any `/_mock/*` management endpoint
- **THEN** that call does not appear in `GET /_mock/requests`
