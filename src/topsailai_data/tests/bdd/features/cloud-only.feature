@cloud-only
Feature: Cloud-only mode
  As a user
  I want to disable the local store and use only the cloud server
  So that every command reads and writes the server without a target flag

  Background:
    Given an isolated topsailai-data store
    And the server has token "bdd-token"
    And I start the HTTP server on port 8080

  Scenario: Default target is the server
    Given cloud-only mode is enabled
    And a scenario file "cloud.md" with content "# cloud\n"
    When I run topsailai-data in cloud-only mode with arguments:
      | create |
      | cloud-object |
      | --description |
      | Cloud description |
      | --from |
      | @cloud.md |
    Then the command should succeed
    And the object "cloud-object" should exist
    And the local store root has no entries

  Scenario: Explicit local target is refused
    Given cloud-only mode is enabled
    When I run topsailai-data in cloud-only mode with arguments:
      | list |
      | -t |
      | local |
    Then the command should fail
    And the error should contain "cloud-only mode"
    And the error should contain "-t local is not allowed"

  Scenario: Missing server URL fails closed
    Given cloud-only mode is enabled without a server URL
    When I run topsailai-data in cloud-only mode with arguments:
      | list |
    Then the command should fail
    And the error should contain "TOPSAILAI_DATA_SERVER_URL"

  Scenario: Local-store commands are refused
    Given cloud-only mode is enabled
    When I run topsailai-data in cloud-only mode with arguments:
      | sync |
      | cloud-object |
    Then the command should fail
    And the error should contain "sync"

  Scenario: Local file encryption still works
    Given cloud-only mode is enabled without a server URL
    And a scenario file "plain.txt" with content "secret\n"
    And a scenario key file "key.txt" with content "passphrase\n"
    When I run topsailai-data in cloud-only mode with arguments:
      | encrypt |
      | @secret.enc |
      | --from |
      | @plain.txt |
      | --key-file |
      | @key.txt |
    Then the command should succeed
    And scenario file "secret.enc" does not contain "secret"
    And the local store root has no entries
