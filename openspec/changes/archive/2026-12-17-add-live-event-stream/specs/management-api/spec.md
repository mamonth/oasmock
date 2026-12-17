# Spec Delta

## MODIFIED Requirements

### Requirement: Request history ordering and cursor
History results SHALL be ordered by the monotonic `seq` sourced from the same global sequence as the live management stream and anchored to the exchange's `request.accepted` event. Because other live events share the sequence, history `seq` values SHALL be treated as sparse and opaque. `from_seq` SHALL be an exclusive direction-aware cursor.

#### Scenario RS.MAPI.53: Default ordering returns newest first
- **WHEN** `order` is omitted
- **THEN** results are returned in descending `seq` order (newest first)

#### Scenario RS.MAPI.54: Explicit ascending order
- **WHEN** `order=asc`
- **THEN** results are returned in ascending `seq` order (oldest first)

#### Scenario RS.MAPI.48: Cursor paging with from_seq
- **WHEN** `from_seq` is provided
- **THEN** `order=asc` returns records with `seq > from_seq` and `order=desc` returns records with `seq < from_seq`, without losing or duplicating records that share a millisecond timestamp

#### Scenario RS.MAPI.106: History seq comes from the accepted live event
- **WHEN** a mock request is accepted with stream sequence `N`, other stream events consume later sequence values, and the exchange later completes
- **THEN** the stored history record has `seq: N`, and `GET /_mock/requests` orders records by these sparse accepted sequence values while `from_seq` continues to page without loss or duplication

#### Scenario RS.MAPI.107: History order follows acceptance order
- **WHEN** request A is accepted before request B but B completes before A
- **THEN** ascending history order lists A before B because each record carries its acceptance sequence

### Requirement: Request history delay and dropped response
Request history items SHALL include the effective delay in milliseconds when a delay was applied, and a dropped exchange SHALL record `responseCode: 0` because no response was written. History SHALL NOT add `durationMs`, `responseWritten`, or `drop` fields. Live request lifecycle events are emitted independently on `/_mock/stream` and do not alter history recording semantics.

#### Scenario RS.MAPI.89: History records effective delay
- **WHEN** a mocked response or push is delivered with an effective delay greater than zero
- **THEN** the recorded history item exposes that delay in milliseconds

#### Scenario RS.MAPI.90: Dropped exchange records zero response code
- **WHEN** a matched HTTP, WS, SignalR, or RPC example drops the transport instead of writing a response
- **THEN** the history item records `responseCode: 0` and exposes no written response body/status

## ADDED Requirements

### Requirement: History remains independent of the live stream
The server SHALL retain request history for `GET /_mock/requests` regardless of whether anyone is subscribed to `/_mock/stream`. Live stream filtering, missing subscribers, subscriber disconnects, or subscriber backpressure overflow SHALL NOT alter history recording, retention, or REST pagination.

#### Scenario RS.MAPI.108: History works without or despite stream subscribers
- **WHEN** mock requests are processed with no stream subscriber, with normal subscribers, and while a slow subscriber is disconnected for queue overflow
- **THEN** `GET /_mock/requests` still returns the recorded exchanges with their history fields and sequence ordering
