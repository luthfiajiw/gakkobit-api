CREATE TABLE lesson_activities (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    lesson_id uuid NOT NULL REFERENCES lessons(id) ON DELETE CASCADE,
    activity_type text NOT NULL CHECK(activity_type IN ('kotoba','kanji','grammar','reading','listening','speaking')),
    title text NOT NULL CHECK(length(btrim(title)) BETWEEN 1 AND 150),
    description text NOT NULL DEFAULT '',
    selection_mode text NOT NULL CHECK(selection_mode IN ('custom','package')),
    -- NULL order marks an archived mapping, preserving learner history.
    order_index int CHECK(order_index>0),
    estimated_minutes int NOT NULL CHECK(estimated_minutes BETWEEN 1 AND 180),
    is_published boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(lesson_id,order_index) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE lesson_activity_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    activity_id uuid NOT NULL REFERENCES lesson_activities(id) ON DELETE CASCADE,
    source_type text NOT NULL,
    source_id uuid NOT NULL,
    item_key text NOT NULL DEFAULT '',
    order_index int CHECK(order_index>0),
    UNIQUE(activity_id,source_type,source_id,item_key),
    UNIQUE(activity_id,order_index) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX lesson_item_lookup ON lesson_activity_items(source_type,source_id,item_key);

-- Package membership is resolved only at selection time. Stored item identities
-- remain stable when teachers reorder the original topic or kanji set.
CREATE VIEW learning_content AS
SELECT 'kotoba'::text AS activity_type,'vocabulary'::text AS source_type,v.id AS source_id,
    ''::text AS item_key,t.level_id,t.id::text AS package_id,t.title::text AS package_title,
    v.kanji AS label,v.hiragana||' · '||v.translation AS detail,v.order_index::bigint AS position
FROM kotoba_vocabularies v JOIN kotoba_topics t ON t.id=v.topic_id WHERE t.is_active AND t.is_visible
UNION ALL
SELECT 'kanji','kanji',id,'',level_id,level_id::text||':'||n,'Set Kanji '||n,character,
    array_to_string(meanings_id,', '),order_index
FROM (SELECT k.*,1+(row_number() OVER(PARTITION BY level_id ORDER BY order_index,id)-1)/20 n
      FROM kanji k WHERE is_published) k
UNION ALL
SELECT 'grammar','grammar',g.id,'',g.level_id,t.id::text,t.title,g.pattern,g.meaning_short,g.order_index
FROM grammar_points g JOIN grammar_topics t ON t.id=g.topic_id WHERE g.is_published AND t.is_published
UNION ALL
SELECT 'reading','reading',id,'',level_id,id::text,title,title,'',1 FROM readings WHERE is_published
UNION ALL
SELECT 'listening','listening',id,'',level_id,id::text,title,title,'',1 FROM listening_sets WHERE is_published
UNION ALL
SELECT 'speaking','kotoba',v.id,x.prefix||v.id,t.level_id,t.id::text,t.title,x.label,x.detail,v.order_index
FROM kotoba_vocabularies v JOIN kotoba_topics t ON t.id=v.topic_id
CROSS JOIN LATERAL (VALUES ('word:',v.kanji,v.translation),('example:',v.example_japanese,v.example_indonesian)) x(prefix,label,detail)
WHERE t.is_active AND t.is_visible AND btrim(x.label)<>''
UNION ALL
SELECT 'speaking','grammar',e.id,'example:'||e.id,g.level_id,g.id::text,g.pattern,e.japanese,e.indonesian,1
FROM grammar_examples e JOIN grammar_points g ON g.id=e.grammar_point_id
JOIN grammar_topics t ON t.id=g.topic_id WHERE g.is_published AND t.is_published AND btrim(e.japanese)<>''
UNION ALL
SELECT 'speaking','reading',r.id,concat('sentence:',r.id,':',p.n-1,':',s.n-1),r.level_id,r.id::text,r.title,
    s.obj->>'text','',p.n*10000+s.n
FROM readings r CROSS JOIN LATERAL jsonb_array_elements(r.annotation->'paragraphs') WITH ORDINALITY p(obj,n)
CROSS JOIN LATERAL jsonb_array_elements(p.obj->'sentences') WITH ORDINALITY s(obj,n)
WHERE r.is_published AND btrim(s.obj->>'text')<>''
UNION ALL
SELECT 'speaking','listening',i.id,concat('turn:',i.id,':',s.n-1),t.level_id,t.id::text,t.title,
    s.obj->>'text','',s.n
FROM listening_items i JOIN listening_sets t ON t.id=i.set_id
CROSS JOIN LATERAL jsonb_array_elements(i.script) WITH ORDINALITY s(obj,n)
WHERE t.is_published AND btrim(s.obj->>'text')<>'';

CREATE VIEW published_learning_items AS
SELECT a.id AS activity_id,a.lesson_id,i.id AS activity_item_id,i.order_index,c.id AS course_id,x.*
FROM lesson_activities a JOIN lesson_activity_items i ON i.activity_id=a.id
JOIN lessons s ON s.id=a.lesson_id JOIN modules m ON m.id=s.module_id
JOIN courses c ON c.id=m.course_id JOIN levels l ON l.id=c.level_id
JOIN learning_content x ON (x.activity_type,x.source_type,x.source_id,x.item_key,x.level_id)=
    (a.activity_type,i.source_type,i.source_id,i.item_key,c.level_id)
WHERE a.order_index IS NOT NULL AND i.order_index IS NOT NULL
    AND a.is_published AND s.is_published AND m.is_published AND c.is_published AND l.is_active;
