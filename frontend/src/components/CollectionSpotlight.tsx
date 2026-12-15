import React, {useEffect, useState} from 'react';
import {Button, Card, Divider, Flex, Skeleton, Text} from '@gravity-ui/uikit';
import {Col, Grid, Row} from '../page-constructor-grid';
import collectionArtwork from '../assets/collection.jpg';
import type {Collection} from '../types';
import {langLabel} from '../genres';
import {plural} from '../utils';

export function CollectionArtwork({size = 'm'}: {size?: 's' | 'm' | 'l'}) {
  return (
    <div className={'bt-collection-artwork bt-collection-artwork--' + size} aria-hidden="true">
      <img src={collectionArtwork} alt="" loading="lazy" decoding="async" draggable={false} />
    </div>
  );
}

function collectionYears(collection: Collection): string {
  const min = collection.year_min || 0;
  const max = collection.year_max || 0;
  if (!min && !max) return '';
  if (!max || min === max) return String(min || max);
  return min + '–' + max;
}

function countLabel(count: number): string {
  return count + ' ' + plural(count, 'книга', 'книги', 'книг');
}

// INPX authors are stored as "Surname Name Patronymic". Long full names do not
// fit a compact collection tile, so use the conventional "Surname N. P." form
// and keep the full name in the tooltip.
function shortAuthor(author: string): string {
  const parts = author.trim().split(/\s+/).filter(Boolean);
  if (parts.length !== 3 || author.length <= 18) return author;
  return parts[0] + ' ' + parts.slice(1).map((part) => part[0].toUpperCase() + '.').join(' ');
}

function CollectionCard({
  collection,
  onOpen,
}: {
  collection: Collection;
  onOpen: (collection: Collection) => void;
}) {
  const years = collectionYears(collection);
  const count =
    collection.matched > 0 && collection.matched < collection.count
      ? `${collection.matched} из ${countLabel(collection.count)}`
      : countLabel(collection.count || collection.matched);
  const meta = [count, years, collection.lang ? langLabel(collection.lang) : ''].filter(Boolean);
  const author =
    collection.distinct_authors && collection.distinct_authors > 3
      ? `${collection.distinct_authors} ${plural(
          collection.distinct_authors,
          'автор',
          'автора',
          'авторов',
        )}`
      : collection.author;
  const authorLabel = author ? shortAuthor(author) : '';

  return (
    <Card
      type="action"
      size="m"
      className="bt-collection-tile"
      onClick={() => onOpen(collection)}
      aria-label={'Открыть коллекцию ' + collection.name}
    >
      <Flex className="bt-collection-tile-body" gap="spacing-3" alignItems="center">
        <div className="bt-collection-tile-art" aria-hidden="true">
          <img src={collectionArtwork} alt="" loading="lazy" decoding="async" draggable={false} />
        </div>

        <Flex
          className="bt-collection-tile-main"
          direction="column"
          gap="spacing-1"
          flexGrow={1}
        >
          <Text
            as="h3"
            variant="subheader-2"
            ellipsisLines={2}
            className="bt-collection-tile-title"
          >
            {collection.name}
          </Text>
          {authorLabel ? (
            <Text
              as="p"
              variant="body-1"
              color="secondary"
              ellipsis
              title={author}
              className="bt-collection-tile-author"
            >
              {authorLabel}
            </Text>
          ) : null}
          <Flex className="bt-collection-tile-meta" gap="spacing-1" alignItems="center" wrap>
            {meta.map((item, index) => (
              <React.Fragment key={item}>
                {index > 0 ? (
                  <Text color="hint" variant="caption-2">
                    ·
                  </Text>
                ) : null}
                <Text color="secondary" variant="caption-2">
                  {item}
                </Text>
              </React.Fragment>
            ))}
          </Flex>
        </Flex>
      </Flex>
    </Card>
  );
}

function CollectionSkeleton() {
  return (
    <div className="bt-collection-tile bt-collection-tile--skeleton" aria-hidden="true">
      <Flex className="bt-collection-tile-body" gap="spacing-3" alignItems="center">
        <Skeleton className="bt-collection-tile-skeleton-art" />
        <Flex className="bt-collection-tile-skeleton-main" direction="column" gap="spacing-2">
          <Skeleton className="bt-collection-tile-skeleton-line bt-collection-tile-skeleton-line--title" />
          <Skeleton className="bt-collection-tile-skeleton-line bt-collection-tile-skeleton-line--short" />
          <Skeleton className="bt-collection-tile-skeleton-line" />
        </Flex>
      </Flex>
    </div>
  );
}

export function CollectionSpotlight({
  collections,
  loading,
  onOpen,
}: {
  collections: Collection[];
  loading: boolean;
  onOpen: (collection: Collection) => void;
}) {
  const [expanded, setExpanded] = useState(false);
  useEffect(() => {
    setExpanded(false);
  }, [collections]);

  if (!loading && !collections.length) return null;
  const visible = expanded ? collections : collections.slice(0, 4);
  const single = collections.length === 1;
  const total = collections.length;

  return (
    <section className="bt-collection-section" aria-labelledby="bt-collection-title">
      <div className="bt-collection-section-head">
        <div>
          <Text as="h2" variant="subheader-1" id="bt-collection-title">
            Коллекции по запросу
          </Text>
          <Text as="p" color="secondary" className="bt-collection-section-subtitle">
            Серии книг, которые нашлись по вашему запросу
          </Text>
        </div>
        {loading ? (
          <Skeleton className="bt-collection-count-skeleton" />
        ) : (
          <div className="bt-collection-section-actions">
            <Text color="secondary" variant="body-1">
              {total} {plural(total, 'коллекция', 'коллекции', 'коллекций')}
            </Text>
            {total > 4 ? (
              <Button view="flat" size="s" onClick={() => setExpanded((value) => !value)}>
                {expanded ? 'Свернуть' : 'Все коллекции'}
              </Button>
            ) : null}
          </div>
        )}
      </div>

      <Grid containerClass="bt-collection-grid">
        <Row>
          {loading
            ? [0, 1, 2].map((index) => (
                <Col key={index} sizes={{all: 12, md: 6, lg: 4, xl: 3}}>
                  <CollectionSkeleton />
                </Col>
              ))
            : visible.map((collection) => (
                <Col
                  key={collection.id}
                  sizes={
                    single
                      ? {all: 12, md: 8, lg: 6, xl: 4}
                      : {all: 12, md: 6, lg: 4, xl: 3}
                  }
                >
                  <CollectionCard collection={collection} onOpen={onOpen} />
                </Col>
              ))}
        </Row>
      </Grid>

      <Divider className="bt-collection-divider" />
    </section>
  );
}
