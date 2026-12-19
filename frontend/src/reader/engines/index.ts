import type {ReaderEngine, ReaderFormat} from '../types';

/**
 * Lazily create the format engine for a book. Engine modules (and the heavy
 * libraries they pull in: foliate-js, pdfjs-dist, djvu-rs) are loaded with
 * dynamic imports only when a book in that format is opened.
 *
 * Reflowable formats — FB2, EPUB, TXT, MOBI, AZW3 and RTF (converted to a
 * safe foliate book by rtf-book.ts) — all use the Foliate engine.
 */
export async function createReaderEngine(format: ReaderFormat): Promise<ReaderEngine> {
  if (format === 'pdf') {
    const {PdfReaderEngine} = await import('./pdf');
    return new PdfReaderEngine();
  }
  if (format === 'djvu') {
    const {DjvuReaderEngine} = await import('./djvu');
    return new DjvuReaderEngine();
  }
  const {FoliateReaderEngine} = await import('./foliate');
  return new FoliateReaderEngine(format);
}
