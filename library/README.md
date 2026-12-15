# Skill library

The library starts empty. Eddystone doesn't ship skill files, so the repo carries no descriptions of anyone else's techniques.

Fill it from books you own: in the app, Library → Add a book. Eddy drafts the book's skills and ideas, each citing its pages, and you review and approve them. Approved entries live in your database and are for your personal use.

You can also load skill files at startup: put them in `library_dir` (default `library/skills/`, which git ignores) or in a folder listed in `extra_library_dirs`. What you put there is your responsibility, including permission to use it.

## File format

One Markdown file per entry, named `<slug>.md`, with front-matter (`slug`, `title`, `framework`, `tags`, `when_to_use`, `sources`) and a body of Purpose / When to use / Steps / Pitfalls / Example. Describe techniques in your own words, and cite the book or manual each comes from.

An entry without a `## Steps` section is an **idea**: something a book defines rather than a technique to practice, such as one schema, one attachment style or a list of needs. Ideas use the same format and sections, minus Steps. Drafting from a book keeps both, Eddy explains an idea from its entry, and a commitment can only use a skill.
