Feature: Store layout and metadata addressing

  The store container holds two sibling trees: object/ for payloads and meta/
  for identity-addressed metadata. A layout marker records the format so an
  unmarked non-empty directory is never mistaken for a fresh store.

  Scenario: A store keeps no Git repository while the audit switch is off
    Given an isolated topsailai-data store
    And the scenario root is an existing Git repository
    When I run topsailai-data with arguments:
      | list |
      | --format |
      | json |
    Then the command succeeds
    And the store layout is initialized
    And the store has no Git repository and no audit commit

  Scenario: A store inside a repository reuses it for local Git audit
    Given an isolated topsailai-data store
    And the scenario root is an existing Git repository
    And the store Git audit auto-commit switch is enabled
    When I run topsailai-data with arguments:
      | list |
      | --format |
      | json |
    Then the command succeeds
    And the store layout is initialized
    And the store Git audit reuses the containing repository with safe exclusions

  Scenario: The store audit commit ignores staged work outside the store
    Given an isolated topsailai-data store
    And the scenario root is an existing Git repository
    And the store Git audit auto-commit switch is enabled
    And a staged file "outside.txt" outside the store
    When I create object "audit-note" from fixture "markdown/valid.md" with description "Audit note"
    Then the command succeeds
    And the store audit commit contains only store paths
    And the staged file "outside.txt" outside the store is still staged

  Scenario: An unmarked non-empty store root is rejected instead of migrated
    Given an isolated topsailai-data store
    And a store root containing an unrelated file "stray.txt"
    When I run topsailai-data with arguments:
      | list |
      | --format |
      | json |
    Then the command fails with "unmarked nonempty store"

  Scenario: Metadata lives under a hashed directory with a separate tags file
    Given an isolated topsailai-data store
    When I create object "layout-note" from fixture "markdown/valid.md" with description "Layout note" and tags "alpha"
    Then the command succeeds
    And object "layout-note" metadata is stored under a hashed directory with a separate tags file
    And the JSON list contains object "layout-note" with tags "alpha"

  Scenario: The data reference is relative to the object tree
    Given an isolated topsailai-data store
    When I create object "ref-note" from fixture "markdown/valid.md" with description "Reference note" and classify "projects/demo"
    Then the command succeeds
    And the data reference of object "ref-note" is relative to the object tree

  Scenario: A classify tag file is not inherited by an object
    Given an isolated topsailai-data store
    When I create object "classify-note" from fixture "markdown/valid.md" with description "Classify note" and classify "projects/demo"
    Then the command succeeds
    And a classify tag file with tag "inherited" beside object "classify-note"
    And object "classify-note" has no tags
