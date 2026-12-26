Feature: Concurrent Sync Safety
  As a user
  I want concurrent sync operations to converge without losing or mixing data
  So that two hosts or two processes can synchronize the same store safely

  Background:
    Given an isolated topsailai-data store
    And the server has token "test-token"
    And I start the HTTP server on port 8080

  Scenario: Two syncs of the same object from one host both succeed
    Given I create object "same-host" on remote with description "remote seed"
    And I create object "same-host" from fixture "markdown/valid.md" with description "local version"
    When two syncs of object "same-host" run at the same time
    Then both commands should succeed
    And the remote object "same-host" should have description "local version"
    And the remote object "same-host" markdown should equal the local markdown

  Scenario: Two hosts syncing the same object leave one complete version
    Given I create object "two-hosts" on remote with description "remote seed"
    And host "alpha" has object "two-hosts" with description "alpha version" and tag "alpha"
    And host "beta" has object "two-hosts" with description "beta version" and tag "beta"
    When host "alpha" and host "beta" sync object "two-hosts" at the same time
    Then both commands should succeed
    And the remote object "two-hosts" holds one complete version from a single host

  Scenario: Two different objects sync at the same time
    Given I create object "obj-a" on remote with description "remote a"
    And I create object "obj-b" on remote with description "remote b"
    And I create object "obj-a" from fixture "markdown/valid.md" with description "local a"
    And I create object "obj-b" from fixture "markdown/valid.md" with description "local b"
    When objects "obj-a" and "obj-b" are synced at the same time
    Then both commands should succeed
    And the remote object "obj-a" should have description "local a"
    And the remote object "obj-b" should have description "local b"

  Scenario: A truncated archive upload leaves the remote payload intact and a retry succeeds
    Given I create object "retry-timeout" on remote with description "remote seed"
    And I create object "retry-timeout" from fixture "markdown/valid.md" with description "local version"
    When a truncated archive upload for object "retry-timeout" is cut mid-body
    Then the remote object "retry-timeout" markdown is unchanged from the seed
    And I sync object "retry-timeout"
    And the command should succeed
    And the remote object "retry-timeout" markdown should equal the local markdown

  Scenario: A local modification during a sync leaves the remote a complete snapshot
    Given I create object "race-local" on remote with description "remote seed"
    And I create object "race-local" with a large payload and description "local version"
    When object "race-local" is synced while it is modified locally
    Then the remote object "race-local" file "data.txt" is a complete snapshot
    And a following sync of object "race-local" converges
