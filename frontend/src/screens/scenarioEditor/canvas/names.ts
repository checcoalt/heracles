/** The names a node or a bus can have, as the backend takes them. */
export const NAME = /^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/;

/** What to say of a name NAME refuses. */
export const NAME_ERROR = 'Start with a letter or a digit; then use letters, digits, -, _ and dots.';
