# X-Net contributor instructions

## Language and internationalization

X-Net is an international project. English is the default language for the codebase and its development workflow.

- Use English for identifiers, comments, test names and descriptions, configuration examples, contributor documentation, commit messages, and pull requests.
- Write developer-facing logs, errors, and diagnostics in English. Use English as the source and fallback language for new or updated user-facing text, including desktop labels and CLI help. Keep user-facing text translatable and preserve existing translations.
- Keep protocol values, command names and flags, configuration keys, and machine-readable output fields stable across locales.
- Use fictional organization names, region-neutral labels, and synthetic network addresses in examples and tests. Use reserved example domains for public-facing placeholders.
- In installation and build instructions, prefer trusted regional mirrors or locally configured package sources. Keep official upstream sources available as fallbacks.

## Instruction files

Keep `AGENTS.md` and `CLAUDE.md` identical. Update both files in the same change.
