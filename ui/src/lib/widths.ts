/**
 * How wide a control is drawn, by what it holds. A control fills its
 * container below the small breakpoint, where every form is one column, and
 * takes its own width from there up, so a priority is not drawn as wide as a
 * URL. Screens size controls through these, never by hand.
 */
export const width = {
  /** Two to four characters: a port, a country code, a short count. */
  digits: 'w-full sm:w-24',
  /** A number with steppers: a priority, a number of days or seconds. */
  number: 'w-full sm:w-32',
  /** A name, a filter, or a choice among named things. */
  name: 'w-full sm:w-80',
  /** A URL, a path, a header value, a text area: the whole column. */
  full: 'w-full',
} as const

export type ControlWidth = keyof typeof width

/** The widest a page read from top to bottom grows: about 700 pixels. */
export const READING_COLUMN = 'w-full max-w-176'
