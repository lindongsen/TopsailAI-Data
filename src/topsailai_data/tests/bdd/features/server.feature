Feature: HTTP Server
  As a user
  I want to run topsailai-data as an HTTP server
  So that I can access my data remotely

  Background:
    Given an isolated topsailai-data store
    And the server has token "bdd-token"
    And I start the HTTP server on port 8080

  Scenario: Server starts successfully
    When I check the server health
    Then the server should be healthy

  Scenario: Create object via HTTP
    When I create object "test-object" via HTTP with description "Test description"
    Then the command should succeed
    And the object "test-object" should exist

  Scenario: List objects via HTTP
    Given I create object "test-object-1" via HTTP with description "Test 1"
    And I create object "test-object-2" via HTTP with description "Test 2"
    When I list objects via HTTP
    Then the command should succeed
    And the output should contain "test-object-1"
    And the output should contain "test-object-2"

  Scenario: Get object via HTTP
    Given I create object "test-object" via HTTP with description "Test description"
    When I get object "test-object" via HTTP
    Then the command should succeed
    And the output should contain "test-object"
    And the output should contain "Test description"

  Scenario: Delete object via HTTP
    Given I create object "test-object" via HTTP with description "Test description"
    When I delete object "test-object" via HTTP
    Then the command should succeed
    And the object "test-object" should not exist

  Scenario: Search objects via HTTP
    Given I create object "test-object" via HTTP with description "Test description" and tags "tag1,tag2"
    When I search for "test" via HTTP
    Then the command should succeed
    And the output should contain "test-object"

  Scenario: Add tag via HTTP
    Given I create object "test-object" via HTTP with description "Test description"
    When I add tag "newtag" to object "test-object" via HTTP
    Then the command should succeed
    And the object "test-object" should have tag "newtag"

  Scenario: Remove tag via HTTP
    Given I create object "test-object" via HTTP with description "Test description" and tags "tag1,tag2"
    When I remove tag "tag1" from object "test-object" via HTTP
    Then the command should succeed
    And the object "test-object" should not have tag "tag1"

  Scenario: Read file via HTTP
    Given I create object "test-object" via HTTP with description "Test description"
    When I read file "test-object.md" from object "test-object" via HTTP
    Then the command should succeed
    And the output should contain the file content

  Scenario: Write file via HTTP
    Given I create object "test-object" via HTTP with description "Test description"
    When I write file "notes.md" to object "test-object" via HTTP with content "Test content"
    Then the command should succeed
    And the file "notes.md" should exist in object "test-object"

  Scenario: Unauthorized request
    When I make an unauthorized request to the server
    Then the request should fail with status 401

  Scenario: Object not found
    When I get object "nonexistent" via HTTP
    Then the request should fail with status 404

  Scenario: Object already exists
    Given I create object "test-object" via HTTP with description "Test description"
    When I create object "test-object" via HTTP with description "Test description"
    Then the request should fail with status 409
  Scenario: Remote show lists the payload file tree
    Given I create object "tree-object" via HTTP with description "Tree description"
    And I write file "notes/a.md" to object "tree-object" via HTTP with content "nested note"
    When I run the CLI with "show tree-object"
    Then the command should succeed
    And the output should contain "--- folder structure ---"
    And the output should contain "notes"
    And the output should contain "a.md"

  Scenario: Remote gc cleans up a creating object
    Given the server has a creating object "half-made"
    When I run the CLI with "gc --status creating"
    Then the command should succeed
    And the output should contain "cleaned up creating object half-made"

  Scenario: Server environment alone does not select the remote store
    Given I create object "target-object" via HTTP with description "Target description"
    When I run the CLI with the server configured but no target flag "show target-object"
    Then the command should fail

  Scenario: The target flag selects the remote store
    Given I create object "target-object" via HTTP with description "Target description"
    When I run the CLI with "show target-object"
    Then the command should succeed
    And the output should contain "Target description"
