Feature: Print the Markdown content of one object in a single call

  Scenario: Print every markdown file of one object with a per-file marker
    Given an isolated topsailai-data store
    And an object "demo" with files:
      | path         | content        |
      | notes/a.md   | alpha token\n  |
      | notes/b.md   | beta token\n   |
      | notes/skip.txt | plain text file\n |
    When I run topsailai-data with arguments:
      | cat-content |
      | demo        |
    Then the command succeeds
    And stdout contains "--- file: notes/a.md ---"
    And stdout contains "alpha token"
    And stdout contains "--- file: notes/b.md ---"
    And stdout contains "beta token"
    And stdout does not contain "plain text file"

  Scenario: Name one file to print only that file
    Given an isolated topsailai-data store
    And an object "demo" with files:
      | path       | content       |
      | notes/a.md | alpha token\n |
      | notes/b.md | beta token\n  |
    When I run topsailai-data with arguments:
      | cat-content |
      | demo        |
      | notes/a.md  |
    Then the command succeeds
    And stdout contains "alpha token"
    And stdout does not contain "beta token"

  Scenario: The output is bounded by the byte budget
    Given an isolated topsailai-data store
    And an object "demo" with files:
      | path       | content       |
      | notes/a.md | alpha token\n |
      | notes/b.md | beta token\n  |
    When I run topsailai-data with arguments:
      | cat-content    |
      | demo           |
      | --max-bytes    |
      | 5              |
    Then the command succeeds
    And stdout contains "omitted: output limit reached"

  Scenario: An unknown object id is an error
    Given an isolated topsailai-data store
    When I run topsailai-data with arguments:
      | cat-content   |
      | nosuchobject  |
    Then the command fails
