# Finding things with search

Search looks through the titles and the text of every page and blog post you may see, in every space. Type in the search box at the top of every screen and press Enter for the full list, or pick one of the first results as they appear.

## Words

Every word you type must appear, in any order. A title that holds a word counts for more than the text.

| Type | Finds |
|---|---|
| `"release plan"` | the words in this order, next to each other |
| `budget OR costs` | pages with either word |
| `plan NOT draft` | pages with plan but without draft |
| `deploy*` | words that start with deploy; `?` stands for one letter. At most three of these in one search |
| `(budget OR costs) 2026` | brackets group words |

Accents do not matter: `coordinator` also finds coördinator, and `Straße` also finds Strasse. Pages with the word as you typed it come first. Put a word in quotes to find it with exactly the accents you typed.

In Chinese, Japanese, Korean and Thai, a word is also found in the middle of a sentence. Search looks for the signs in the order you typed them and does not know where a word begins, so it can also find them as part of another word. In a very long page of such text, past about 16,000 signs, search no longer knows which signs stand next to each other. It can then miss a word of three signs or more that stands inside a sentence there, and `NOT` with such a word, or with words in quotes, can leave the page in the results.

A search reads the first 20 words, and the first 1,000 characters of what you type.

`AND`, `OR` and `NOT` are written in capitals. Signs between letters split a word, so `foo:bar` looks for foo and bar.

## Filters

A filter narrows the results without being a word to find. The buttons above the results do the same, and turn into these words, so a typed search and the buttons mean the same thing.

| Type | Finds |
|---|---|
| `space:DOC` | only pages in the space with the key DOC |
| `label:howto` | only pages with the label howto |
| `author:anna` | only pages that a person whose name holds anna created or last changed |
| `title:onboarding` | the words in the title |

## What you see

Search shows only what you may open. A page you may not see never appears, not as a result, not in a count and not as a suggestion.
