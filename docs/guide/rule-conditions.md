# Conditions of a rule: values, patterns, pages, people and searches

A condition decides whether a rule goes on. This guide covers the four conditions that look at values, at the details of a page, at a person and at a search. The others (a label, a status, words in the title or the text, how old a page is, a space, a parent page, who made the page) need no explanation.

A condition that cannot tell whether it holds makes the whole rule do nothing, and the log of the run says why. It never counts as a no, so putting it inside *Does not hold* never turns it into a yes.

## Values

The condition *Compare values* takes a first value, a comparison and a second value. Each value is text you type, a value of the run such as the title of the page, or both. The values are filled in first, as the rule's account sees the page: a value of something the account may not see stays empty.

Beside each of these texts is a button, *Put a value into* the field. It opens a card that lists the values a condition can read: the title, address, author and owner of the page, and the name of the rule. Search it by words, choose one, and its placeholder is put where your cursor was. The card lists only what the server will accept for that place, so a value that cannot be given is not offered.

- **Text comparisons:** equals, does not equal, starts with, contains, does not contain, and the three that take a pattern. Capital and small letters count as the same, unless you tick *Capital and small letters differ*. Spaces at both ends of a value are left out.
- **Empty second value:** with *equals* it asks whether the first value is empty; with *does not equal* it asks whether it is not. The other comparisons need a second value.
- **Numbers and days:** *is less than*, *is less than or equal to*, *is more than* and *is more than or equal to* put two numbers in order, or two days. A number is digits with an optional sign and one decimal point, such as 12 or -3.5, with at most 15 digits on each side of the point. A day is written 2026-12-07, or with a time as 2026-12-07T09:30:00Z, and is compared by its day in UTC. If one of the values is neither, or one is a number and the other a day, the rule cannot tell, does nothing, and says so in the log.

Example: first value `{page.title}`, comparison *contains*, second value `draft`. A page titled *My draft plan* holds.

## Patterns

A pattern describes text in the RE2 syntax. *Has a part that matches the pattern* holds when some part of the first value fits it; *matches the pattern as a whole* holds when all of it does; *does not match the pattern* holds when it does not match as a whole.

- A pattern is at most 200 characters, counted after its values are filled in, and may not be so large that it is slow: a repeat such as `{0,1000}` is counted once for every repetition, so a few of them together are refused.
- It never takes long, however long the text is: this syntax has no backtracking.
- A value filled into a pattern is read as plain letters, so a title with a dot or a bracket in it never changes what the pattern means.
- A pattern that cannot be read is a problem beside its field, before the rule can be turned on.

Example: comparison *matches the pattern as a whole*, second value `Plan [0-9]+`. The title *Plan 42* holds, and *Plan 42 final* does not.

## Details of the page

A page condition holds when every one of its rows holds (at most 10 rows). Each row picks one field with its comparison:

| Field | Comparisons |
|---|---|
| Title, text, status | those for text |
| Labels | those for text; *equals* holds when some label does, *does not equal* when none does; an empty value asks whether the page has no label |
| Date made, date changed, date of review | equals and does not equal (the same day), and the four that put days in order; an empty value with equals asks whether there is no date |
| Author, owner, last editor | is one of, is none of the people you choose (1 to 20) |
| Archived, restricted, comments closed | is or is not, yes or no |

## A person

A person condition tests one person: the person who caused the run, the author, the owner or the last editor of the page. It holds when that person is one of the people you chose, or is in one of the groups you chose (at most 20 of each). To ask that someone is not one of them, put it inside *Does not hold*.

A run on a schedule or from an incoming call has no person who caused it. In a test, you stand in as the person who caused the event, and the test says so.

## A search

A query condition holds when the page is among the results of a search, for the account of the rule. It is the search of the search box (see [Finding things with search](searching.md)), with the same words, filters and fields, and the rule finds only what its account may see. Archived pages count; ask for what you want with a condition on *Archived*.

A rule is stricter than the box. The box tries to understand a query that is wrong and searches for something else. A rule refuses it, and says where and why, because a rule that acts on the wrong search could act on the wrong pages. It refuses, among others:

- a field that does not exist, a field with nothing after its colon, and a bracket or quote that is not closed;
- `label:`, `space:` and `author:` inside a choice of OR, after NOT, or given twice;
- a word that starts with a wildcard, more than 20 words, and more than 3 words with a wildcard inside them (a star at the end of a word does not count);
- `author:` when the account may not look at profiles.

A rule holds at most 3 query conditions, each at most 1,000 characters.
