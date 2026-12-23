Feature: Content search across several objects

  Scenario: Search the markdown files of two objects in one run
    Given an isolated topsailai-data store
    And an object "one" with files:
      | path          | content                    |
      | nested/a.md   | quick note\n               |
      | ignored.txt   | quick inside a text file\n |
    And an object "two" with files:
      | path          | content              |
      | two.md        | quick from the second\n |
    When I run topsailai-data with arguments:
      | search-content |
      | quick          |
      | --object       |
      | one,two        |
    Then the command succeeds
    And stdout contains "object: one"
    And stdout contains "file: nested/a.md"
    And stdout contains "1:quick note"
    And stdout contains "object: two"
    And stdout contains "1:quick from the second"

  Scenario: Files without the markdown extension are never searched
    Given an isolated topsailai-data store
    And an object "demo" with files:
      | path      | content                 |
      | note.txt  | needle inside a text file\n |
    When I run topsailai-data with arguments:
      | search-content |
      | needle         |
      | --object       |
      | demo           |
    Then the command succeeds
    And stdout does not contain "needle"
    And stdout contains "[]"

  Scenario: Matching is case-insensitive unless case sensitivity is requested
    Given an isolated topsailai-data store
    And an object "demo" with files:
      | path    | content      |
      | note.md | Alpha beta\n |
    When I run topsailai-data with arguments:
      | search-content |
      | alpha          |
      | --object       |
      | demo           |
    Then the command succeeds
    And stdout contains "1:Alpha beta"
    When I run topsailai-data with arguments:
      | search-content   |
      | alpha            |
      | --object         |
      | demo             |
      | --case-sensitive |
    Then the command succeeds
    And stdout does not contain "Alpha beta"

  Scenario: Context lines surround each match
    Given an isolated topsailai-data store
    And an object "demo" with files:
      | path    | content              |
      | note.md | alpha\nbeta\ngamma\n |
    When I run topsailai-data with arguments:
      | search-content |
      | beta           |
      | --object       |
      | demo           |
      | --context      |
      | 1              |
    Then the command succeeds
    And stdout contains "1-alpha"
    And stdout contains "2:beta"
    And stdout contains "3-gamma"

  Scenario: The pattern is rejected before any object is read
    Given an isolated topsailai-data store
    When I run topsailai-data with arguments:
      | search-content |
      | (              |
      | --object       |
      | missing        |
    Then the command fails with "invalid regular expression"

  Scenario: An unknown object id fails instead of returning an empty result
    Given an isolated topsailai-data store
    And an object "demo" with files:
      | path    | content |
      | note.md | alpha\n |
    When I run topsailai-data with arguments:
      | search-content |
      | alpha          |
      | --object       |
      | nope           |
    Then the command fails with "not found"

  Scenario: A missing object list is refused
    Given an isolated topsailai-data store
    When I run topsailai-data with arguments:
      | search-content |
      | alpha          |
    Then the command fails with "--object <id> is required"

  Scenario: Content search does not count as an object read
    Given an isolated topsailai-data store
    And an object "stable" with files:
      | path      | content           |
      | stable.md | needle present\n |
      | other.md  | no match here\n |
    And I record the stat of object "stable"
    When I run topsailai-data with arguments:
      | search-content |
      | needle         |
      | --object       |
      | stable         |
    Then the command succeeds
    And stdout contains "1:needle present"
    And the stat of object "stable" is unchanged
