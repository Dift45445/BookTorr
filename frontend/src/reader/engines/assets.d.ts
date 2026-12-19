// Vite `?url` asset import used to resolve the pdf.js worker in the bundle.
declare module 'pdfjs-dist/build/pdf.worker.min.mjs?url' {
  const workerUrl: string;
  export default workerUrl;
}
