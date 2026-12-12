import { AppLink } from '@/components/RouterLinks'
import { Screen } from '@/components/Screen'
import { Text } from '@/design-system/components/Text'

/** An address the app has no screen for. */
export function NotFoundScreen() {
  return (
    <Screen title="Page not found">
      <Text>There is no page at this address.</Text>
      <AppLink to="/">Go to the dashboard</AppLink>
    </Screen>
  )
}
