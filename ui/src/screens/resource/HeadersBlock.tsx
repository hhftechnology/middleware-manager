import { useState } from 'react'
import { FileText } from 'lucide-react'

import { keys } from '@/api/keys'
import { resourcesApi, type Resource } from '@/api/resources'
import { ChangeError } from '@/components/ChangeError'
import { useProblems } from '@/components/useProblems'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { TextArea } from '@/design-system/components/TextArea'
import { formatHeaderLines, parseHeaderLines } from '@/lib/headers'
import { parseStringMap } from '@/lib/json'
import { width } from '@/lib/widths'

import { useChange } from '../shared/useChange'

/** Request headers Traefik adds before passing a request on. */
export function HeadersBlock({ resource, locked }: { resource: Resource; locked: boolean }) {
  const [text, setText] = useState(formatHeaderLines(parseStringMap(resource.custom_headers)))
  const problems = useProblems<'headers'>()
  const save = useChange((headers: Record<string, string>) => resourcesApi.setHeaders(resource.id, headers), {
    invalidate: [keys.resources.all],
    success: 'Request headers saved',
  })

  const submit = () => {
    const parsed = parseHeaderLines(text)
    if (!parsed.ok) {
      problems.report({ headers: parsed.error })
      return
    }
    save.mutate(parsed.headers)
  }

  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={FileText}>Request headers</ContentBlock.Header>
      <ContentBlock.Content>
        <Form
          aria-label="Request headers"
          onSubmit={(event) => {
            event.preventDefault()
            submit()
          }}
        >
          <ChangeError error={save.error} />
          <Field
            name="custom-headers"
            label="Headers to add"
            description="One per line, as Name: value. Useful when the app behind needs to know its public host."
            {...problems.field('headers')}
          >
            <TextArea className={width.full}
              rows={4}
              value={text}
              onValueChange={(next) => {
                setText(next)
                problems.clear('headers')
              }}
              disabled={locked}
            />
          </Field>
          <Form.Actions>
            <Button type="submit" appearance="secondary" disabled={locked || save.isPending}>
              Save headers
            </Button>
          </Form.Actions>
        </Form>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
