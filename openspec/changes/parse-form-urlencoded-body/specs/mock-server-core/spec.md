# Spec Delta

## ADDED Requirements

### Requirement: Form-urlencoded request body parsing
The mock server SHALL decode `application/x-www-form-urlencoded` request bodies into named fields for runtime expression evaluation. Media type matching SHALL be case-insensitive and SHALL ignore parameters such as charset. A single value SHALL become a string, a repeated key SHALL become an array, URL-encoding SHALL be decoded, and an empty value SHALL become an empty string.

#### Scenario RS.MSC.54: Evaluating form-urlencoded body expression
- **WHEN** expression `{$request.body.newClientOrderId}` appears
- **AND** the request body is `application/x-www-form-urlencoded` containing `newClientOrderId=abc`
- **THEN** the expression evaluates to `abc`

#### Scenario RS.MSC.55: Reading repeated form field as array
- **WHEN** the form body contains the same key more than once
- **THEN** `{$request.body.<key>}` evaluates to an array of the values in request order

#### Scenario RS.MSC.56: Decoding URL-encoded form values
- **WHEN** a form value contains `+` or `%XX` escapes
- **THEN** the expression evaluates to the decoded text

#### Scenario RS.MSC.57: Reading an empty form value
- **WHEN** a form field is present with an empty value
- **THEN** the expression evaluates to an empty string rather than an unresolved expression

#### Scenario RS.MSC.58: Coercing form value by request schema type
- **WHEN** a form field is declared as integer, number, boolean, or array in the operation's request-body schema
- **THEN** the expression evaluates to the converted typed value

#### Scenario RS.MSC.59: Falling back to string when no type or conversion applies
- **WHEN** a form field has no declared type, or its value cannot be converted to the declared type
- **THEN** the expression evaluates to the original string value

#### Scenario RS.MSC.60: Falling back to another request-body schema for type hints
- **WHEN** the operation declares no `application/x-www-form-urlencoded` schema
- **THEN** form field type hints are taken from another declared request-body media type such as `application/json`
