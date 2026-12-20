-- name: Available :many
SELECT g.source, (g.amount-coalesce(sum(a.qty) FILTER (WHERE o.state IN ('held','sent','review','paid')),0))::bigint AS available
FROM grants g LEFT JOIN allocations a USING(app,source)
LEFT JOIN operations o ON a.app=o.app AND a.id=o.id
WHERE g.app=$1 AND g.member=$2 AND g.currency=$3 AND NOT g.reversed AND (g.expires IS NULL OR g.expires>now())
GROUP BY g.app,g.source ORDER BY g.expires NULLS LAST,g.source;

-- name: History :many
SELECT seq,id,event,points,created,currency FROM events WHERE app=$1 AND member=$2 AND currency=$3 AND seq<$4 ORDER BY seq DESC LIMIT 100;
