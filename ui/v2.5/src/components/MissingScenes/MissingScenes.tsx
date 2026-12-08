import React, { useMemo, useState } from "react";
import { Badge, Button, ButtonGroup, Card, Form } from "react-bootstrap";
import { Link, useLocation } from "react-router-dom";
import { FormattedMessage, useIntl } from "react-intl";
import * as GQL from "src/core/generated-graphql";
import { LoadingIndicator } from "../Shared/LoadingIndicator";
import { ErrorMessage } from "../Shared/ErrorMessage";
import { PerformerSelect, StudioSelect } from "../Shared/Select";
import TextUtils from "src/utils/text";

const PER_PAGE = 40;

type Kind = "performer" | "studio";

function readParams(search: string): { kind: Kind; id?: string } {
  const params = new URLSearchParams(search);
  const studio = params.get("studio");
  if (studio) {
    return { kind: "studio", id: studio };
  }
  return { kind: "performer", id: params.get("performer") ?? undefined };
}

const CatalogCard: React.FC<{
  scene: GQL.StashBoxCatalogQuery["stashBoxCatalog"]["scenes"][number];
}> = ({ scene }) => {
  const intl = useIntl();
  const link = scene.url || scene.remote_url;
  const title =
    scene.title ||
    intl.formatMessage({ id: "missing_scenes.untitled" }, { id: scene.code });

  return (
    <Card className="missing-scene-card">
      <a href={link} target="_blank" rel="noopener noreferrer">
        {scene.image ? (
          <img
            className="missing-scene-image"
            src={scene.image}
            alt=""
            loading="lazy"
          />
        ) : (
          <div className="missing-scene-image missing-scene-noimage" />
        )}
      </a>
      <Card.Body>
        <a
          className="missing-scene-title"
          href={link}
          target="_blank"
          rel="noopener noreferrer"
        >
          {title}
        </a>
        <div className="text-muted small">
          {[
            scene.date,
            scene.studio,
            scene.duration > 0
              ? TextUtils.secondsToTimestamp(scene.duration)
              : "",
          ]
            .filter((s) => s)
            .join(" · ")}
        </div>
        {scene.performers.length > 0 && (
          <div className="small">{scene.performers.join(", ")}</div>
        )}
        <div className="mt-1">
          {scene.local_scene_id ? (
            <Link to={`/scenes/${scene.local_scene_id}`}>
              <Badge variant="success">
                <FormattedMessage id="missing_scenes.in_library" />
              </Badge>
            </Link>
          ) : (
            <Badge variant="secondary">
              <FormattedMessage id="missing_scenes.missing" />
            </Badge>
          )}{" "}
          <a href={scene.remote_url} target="_blank" rel="noopener noreferrer">
            <Badge variant="info">
              <FormattedMessage id="missing_scenes.stash_box_page" />
            </Badge>
          </a>
        </div>
      </Card.Body>
    </Card>
  );
};

interface ICatalogListProps {
  kind: Kind;
  entityID?: string;
}

// StashBoxCatalogList lists the stash-box scenes of a performer or studio,
// hiding by default the ones already in the library.
export const StashBoxCatalogList: React.FC<ICatalogListProps> = ({
  kind,
  entityID,
}) => {
  const intl = useIntl();
  const [endpoint, setEndpoint] = useState<string | undefined>();
  const [page, setPage] = useState(1);
  const [onlyMissing, setOnlyMissing] = useState(true);

  // start over when another performer or studio is chosen
  const [shownFor, setShownFor] = useState(`${kind}:${entityID}`);
  if (shownFor !== `${kind}:${entityID}`) {
    setShownFor(`${kind}:${entityID}`);
    setEndpoint(undefined);
    setPage(1);
  }

  const { data, loading, error } = GQL.useStashBoxCatalogQuery({
    skip: !entityID,
    variables: {
      input: {
        performer_id: kind === "performer" ? entityID : undefined,
        studio_id: kind === "studio" ? entityID : undefined,
        stash_box_endpoint: endpoint,
        page,
        per_page: PER_PAGE,
      },
    },
  });

  if (!entityID) {
    return (
      <p className="text-muted">
        <FormattedMessage id="missing_scenes.choose" />
      </p>
    );
  }
  if (loading) {
    return <LoadingIndicator />;
  }
  if (error) {
    return <ErrorMessage error={error.message} />;
  }

  const catalog = data?.stashBoxCatalog;
  if (!catalog) {
    return null;
  }

  const scenes = catalog.scenes.filter(
    (s) => !onlyMissing || !s.local_scene_id
  );
  const pages = Math.max(1, Math.ceil(catalog.count / PER_PAGE));

  return (
    <div className="missing-scenes">
      <Form className="mb-2">
        {catalog.endpoints.length > 1 && (
          <Form.Control
            as="select"
            className="input-control mb-2"
            value={catalog.endpoint}
            onChange={(e) => {
              setEndpoint(e.currentTarget.value);
              setPage(1);
            }}
          >
            {catalog.endpoints.map((e) => (
              <option key={e} value={e}>
                {e}
              </option>
            ))}
          </Form.Control>
        )}
        <Form.Check
          id={`only-missing-${kind}-${entityID}`}
          checked={onlyMissing}
          onChange={() => setOnlyMissing(!onlyMissing)}
          label={intl.formatMessage({ id: "missing_scenes.only_missing" })}
        />
      </Form>
      <p>
        <FormattedMessage
          id="missing_scenes.summary"
          values={{
            count: catalog.count,
            endpoint: catalog.endpoint,
            inLibrary: catalog.in_library,
            shown: catalog.scenes.length,
          }}
        />
      </p>
      {scenes.length === 0 ? (
        <p className="text-muted">
          <FormattedMessage id="missing_scenes.none_missing" />
        </p>
      ) : (
        <div className="missing-scenes-grid">
          {scenes.map((s) => (
            <CatalogCard key={s.remote_id} scene={s} />
          ))}
        </div>
      )}
      <div className="d-flex align-items-center justify-content-center my-3">
        <ButtonGroup>
          <Button
            variant="secondary"
            disabled={page <= 1}
            onClick={() => setPage(page - 1)}
          >
            <FormattedMessage id="actions.previous_action" />
          </Button>
          <Button variant="secondary" disabled>
            {page} / {pages}
          </Button>
          <Button
            variant="secondary"
            disabled={page >= pages}
            onClick={() => setPage(page + 1)}
          >
            <FormattedMessage id="actions.next_action" />
          </Button>
        </ButtonGroup>
      </div>
    </div>
  );
};

export const MissingScenes: React.FC = () => {
  const intl = useIntl();
  const location = useLocation();
  const initial = useMemo(() => readParams(location.search), [location.search]);

  const [kind, setKind] = useState<Kind>(initial.kind);
  const [entityID, setEntityID] = useState<string | undefined>(initial.id);

  function selectKind(k: Kind) {
    setKind(k);
    setEntityID(undefined);
  }

  function renderSelect() {
    const ids = entityID ? [entityID] : [];
    const onSelect = (items: { id: string }[]) => setEntityID(items[0]?.id);

    if (kind === "studio") {
      return <StudioSelect ids={ids} onSelect={onSelect} isClearable={false} />;
    }
    return (
      <PerformerSelect ids={ids} onSelect={onSelect} isClearable={false} />
    );
  }

  return (
    <div className="missing-scenes container-fluid">
      <h4>
        <FormattedMessage id="missing_scenes.title" />
      </h4>
      <p className="text-muted">
        <FormattedMessage id="missing_scenes.description" />
      </p>
      <ButtonGroup className="mb-2">
        <Button
          variant={kind === "performer" ? "primary" : "secondary"}
          onClick={() => selectKind("performer")}
        >
          {intl.formatMessage({ id: "performer" })}
        </Button>
        <Button
          variant={kind === "studio" ? "primary" : "secondary"}
          onClick={() => selectKind("studio")}
        >
          {intl.formatMessage({ id: "studio" })}
        </Button>
      </ButtonGroup>
      <div className="missing-scenes-select mb-3">{renderSelect()}</div>
      <StashBoxCatalogList kind={kind} entityID={entityID} />
    </div>
  );
};

export default MissingScenes;
