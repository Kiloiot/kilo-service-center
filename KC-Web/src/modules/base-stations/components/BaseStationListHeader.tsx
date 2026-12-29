import { Box, Button, Typography, useTheme } from "@mui/material";

import { useStationAllowance } from "@hooks/useBaseStations";
import { BASE_STATIONS_PAGE } from "@constants/messages";
import { SecurityIcon } from "@theme/icons";

interface BaseStationListHeaderProps {
  onAdd: () => void;
}

export default function BaseStationListHeader({
  onAdd,
}: BaseStationListHeaderProps) {
  const theme = useTheme();
  const { data: allowance } = useStationAllowance();
  return (
    <Box
      sx={{
        display: "flex",
        justifyContent: "space-between",
        alignItems: "center",
        mb: theme.spacing(3),
      }}
    >
      <Box>
        <Typography variant="h4" component="h1">
          {BASE_STATIONS_PAGE.TITLE}
        </Typography>
        {allowance && (
          <Typography variant="body2" color="text.secondary">
            {allowance.limit > 0
              ? `${allowance.held} ${BASE_STATIONS_PAGE.STATION_COUNT_OF_LIMIT} ${allowance.limit}`
              : `${allowance.held} ${BASE_STATIONS_PAGE.STATION_COUNT_ONLY}`}
          </Typography>
        )}
      </Box>
      <Button variant="contained" startIcon={<SecurityIcon />} onClick={onAdd}>
        {BASE_STATIONS_PAGE.ADD_BASE_STATION}
      </Button>
    </Box>
  );
}
