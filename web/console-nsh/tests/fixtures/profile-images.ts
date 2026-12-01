// Images for the profile image tests: 12 by 8 points, small enough to read here.
const png = (data: string) => `data:image/png;base64,${data}`;

export const IMAGES: Record<string, string> = {
  none: "",
  /** Opaque red. */
  photo: png("iVBORw0KGgoAAAANSUhEUgAAAAwAAAAICAIAAABChommAAAAFUlEQVR4nGM8oaHBQAgwEVQx7BUBAEynASjuhSTPAAAAAElFTkSuQmCC"),
  /** Red in its middle, see-through at its sides. */
  partial: png("iVBORw0KGgoAAAANSUhEUgAAAAwAAAAICAYAAADN5B7xAAAAGUlEQVR4nGNgQAInGBj+Y8MMuMCoBmppAABHH1VRV9eySQAAAABJRU5ErkJggg=="),
  /** Not an image at all: its load fails. */
  broken: png("AAAA"),
  /** A whole header (12 by 8) over damaged data: Chrome loads it and paints nothing. */
  damaged: png("iVBORw0KGgoAAAANSUhEUgAAAAwAAAAICAIAAABChommAAAAKElEQVRVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVL4j4fwAAAABJRU5ErkJggg=="),
  /** See-through all over. */
  clear: png("iVBORw0KGgoAAAANSUhEUgAAAAwAAAAICAYAAADN5B7xAAAADklEQVR4nGNgGAWDAQAAAYgAAfJhrFEAAAAASUVORK5CYII="),
};
