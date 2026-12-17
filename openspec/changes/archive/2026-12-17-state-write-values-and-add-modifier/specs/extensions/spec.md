# Spec Delta

## ADDED Requirements

### Requirement: Runtime expression add modifier

The mock server SHALL support an `add:<number>` value modifier after `|` in
runtime expressions. It SHALL coerce a numeric or numeric-string base and parse
the argument as a finite numeric literal allowing an optional sign, decimals,
exponent notation, and surrounding whitespace, then return `base + argument` as
a JSON number without mutating state. Numbers use float64, so integers above
2^53 may lose precision; no other arithmetic or modifier chaining is introduced.

#### Scenario RS.EXT.63: Adding a positive integer

- **WHEN** expression `{$state.seq|add:1}` evaluates and `seq` is 41
- **THEN** the result is the JSON number 42

#### Scenario RS.EXT.64: Adding a negative number

- **WHEN** expression `{$state.depth.TONUSDT.lastUpdateId|add:-1}` evaluates and
  `lastUpdateId` is 1000
- **THEN** the result is the JSON number 999

#### Scenario RS.EXT.65: Accepting signed decimal, exponent, and whitespace arguments

- **WHEN** the `add` argument uses a signed decimal, exponent notation, or
  surrounding whitespace such as `add:-1.5`, `add:1e2`, or `add: 2`
- **THEN** the argument parses and the result equals the base plus the numeric
  value

#### Scenario RS.EXT.66: Coercing a numeric string base

- **WHEN** the base value is the numeric string `"100"` and the modifier is
  `add:2.5`
- **THEN** the result is the JSON number 102.5

### Requirement: Add modifier evaluation errors

An `add` modifier SHALL produce an expression evaluation error when the base
value is missing or non-numeric (including boolean, object, array, or
non-numeric string), or when the argument is missing, empty, non-numeric, or
non-finite (NaN/Inf). It SHALL NOT fall back to a literal or zero value.

#### Scenario RS.EXT.67: Rejecting missing or non-numeric bases

- **WHEN** `add` evaluates against a missing base or a non-numeric base such as
  a boolean or object
- **THEN** expression evaluation returns an error

#### Scenario RS.EXT.68: Rejecting invalid or non-finite arguments

- **WHEN** the `add` argument is missing, empty, non-numeric, or non-finite such
  as `NaN` or `Inf`
- **THEN** expression evaluation returns an error

### Requirement: Add modifier error policies

Expression evaluation errors from the `add` modifier SHALL follow the existing
context policies: management pushed- and fired-payload evaluation SHALL reject
the request with HTTP 400, condition matching SHALL fail closed, and embedded
template rendering SHALL leave a failed token verbatim.

#### Scenario RS.EXT.69: Rejecting failing add expressions in pushed and fired payloads

- **WHEN** a management pushed payload or fired-event payload contains a failing
  `add` expression
- **THEN** the server responds with HTTP 400

#### Scenario RS.EXT.70: Condition matching fails closed on a failing add expression

- **WHEN** an `x-mock-match` condition contains a failing `add` expression
- **THEN** the condition does not match

#### Scenario RS.EXT.71: Embedded failing add expressions remain verbatim

- **WHEN** a string value embeds a failing `add` expression alongside literal
  text and is rendered as a payload or header
- **THEN** the failed expression token remains verbatim under lenient embedded
  rendering
