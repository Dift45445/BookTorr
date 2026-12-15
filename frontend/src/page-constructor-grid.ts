// BookTorr only needs PageConstructor's standalone Bootstrap grid. Importing
// the package root pulls the full content-page runtime (Monaco, Swiper,
// Player) and its webpack-style CSS imports, so use the grid module directly.
export {Col, Grid, Row} from '../node_modules/@gravity-ui/page-constructor/build/esm/grid/index.js';
