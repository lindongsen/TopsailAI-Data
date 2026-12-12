Feature: Push, Pull, and Sync Commands
  As a user
  I want to synchronize objects between local and remote servers
  So that I can keep my data consistent across multiple locations

  Background:
    Given an isolated topsailai-data store
    And the server has token "test-token"
    And I start the HTTP server on port 8080

  Scenario: Push new object to remote
    Given I create object "push-test" from fixture "markdown/valid.md" with description "Push test object"
    When I push object "push-test" to remote
    Then the command should succeed
    And the object "push-test" should exist on remote

  Scenario: Push rejected when remote is newer
    Given I create object "conflict-test" from fixture "markdown/valid.md" with description "Local version"
    And I create object "conflict-test" on remote with description "Remote version" and updated timestamp
    When I push object "conflict-test" to remote
    Then the command should fail
    And the error should contain "remote is newer"

  Scenario: Pull updates local when remote is newer
    Given I create object "pull-test" from fixture "markdown/valid.md" with description "Local version"
    And I create object "pull-test" on remote with description "Remote version" and updated timestamp
    When I pull object "pull-test" from remote
    Then the command should succeed
    And the local object "pull-test" should have description "Remote version"

  Scenario: Pull creates when local doesn't exist
    Given I create object "new-pull" on remote with description "New object from remote"
    When I pull object "new-pull" from remote
    Then the command should succeed
    And the object "new-pull" should exist locally

  Scenario: Sync bidirectional by timestamp
    Given I create object "sync-test" from fixture "markdown/valid.md" with description "Initial"
    And I create object "sync-test" on remote with description "Remote update" and updated timestamp
    When I sync object "sync-test"
    Then the command should succeed
    And the local object "sync-test" should have description "Remote update"

  Scenario: Force override with --force flag
    Given I create object "force-test" from fixture "markdown/valid.md" with description "Local version"
    And I create object "force-test" on remote with description "Remote version" and updated timestamp
    When I push object "force-test" to remote with --force
    Then the command should succeed
    And the remote object "force-test" should have description "Local version"

  Scenario: Dry-run doesn't write changes
    Given I create object "dryrun-test" from fixture "markdown/valid.md" with description "Dry run test"
    When I push object "dryrun-test" to remote with --dry-run
    Then the command should succeed
    And the object "dryrun-test" should not exist on remote
    And the output should contain "would push"

  Scenario: Error when remote unconfigured
    Given I create object "unconfigured-test" from fixture "markdown/valid.md" with description "Test object"
    And the remote server URL is not configured
    When I push object "unconfigured-test" to remote
    Then the command should fail
    And the error should contain "remote server not configured"
  Scenario: Pushed markdown round-trips to the remote byte for byte
    Given I create object "roundtrip-push" from fixture "markdown/valid.md" with description "Round trip push"
    When I push object "roundtrip-push" to remote
    Then the command should succeed
    And the remote object "roundtrip-push" markdown should equal the local markdown

  Scenario: Pulled markdown round-trips into a fresh local store byte for byte
    Given I create object "roundtrip-pull" from fixture "markdown/valid.md" with description "Round trip pull"
    And I push object "roundtrip-pull" to remote
    And I remove the local object "roundtrip-pull" completely
    When I pull object "roundtrip-pull" from remote
    Then the command should succeed
    And the local object "roundtrip-pull" markdown should equal fixture "markdown/valid.md"
