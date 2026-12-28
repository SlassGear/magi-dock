// Whether the timeline follows its newest row. It does until the reader
// scrolls up, and again once they are back at the end. A scroll event alone
// does not say who scrolled: it comes a frame after the page put the
// timeline somewhere, and by then rows measured at their real height may
// have made it longer.

// This near the end counts as being there.
const NEAR = 60;

export type Extent = {
  scrollTop: number;
  scrollHeight: number;
  clientHeight: number;
};

export class Following {
  on = true;
  // Where the page last put the timeline, or the reader came to its end.
  private put = 0;

  // The page scrolled it: to the end, or to keep a row in its place.
  placed(top: number) {
    this.put = top;
  }

  // A scroll event: the reader left the end only if the timeline is above
  // where it was put.
  scrolled({ scrollTop, scrollHeight, clientHeight }: Extent) {
    if (scrollHeight - scrollTop - clientHeight < NEAR) {
      // Never lower while following: a slow scroll up has to add up.
      this.put = this.on ? Math.max(this.put, scrollTop) : scrollTop;
      this.on = true;
    } else if (scrollTop < this.put - 1) this.on = false;
  }
}
